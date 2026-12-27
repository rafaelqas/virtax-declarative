// Package double is a gRPC double of the Virtax v0.1.21 control plane for tests.
// It keeps the rules that a provider can get wrong: asynchronous readiness, typed
// refusals, memory steps, dead workers and server-side ordering. Each rule cites
// cluster/src/apply.rs of the pinned upstream commit. It is a reading of that
// code, not Virtax itself, and it runs no guests: guest memory is a small emulated
// Redis and guest storage is one file per disk. No shipped package imports it.
package double

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/protoadapt"

	c "virtax-declarative/internal/proto/cluster"
	d "virtax-declarative/internal/proto/control/disk"
	m "virtax-declarative/internal/proto/control/machine"
	n "virtax-declarative/internal/proto/control/network"
	p "virtax-declarative/internal/proto/control/point"
	v "virtax-declarative/internal/proto/machine"
)

const step = 128 << 20 // apply.rs: STEP

// Guest is the emulated in-memory process state of a machine.
type Guest struct {
	RunID string
	KV    map[string]string
	Cache map[string]string // files as this guest sees them until it drops its page cache
	Since time.Time
}

func newGuest() *Guest {
	var b [20]byte
	rand.Read(b[:])
	return &Guest{RunID: fmt.Sprintf("%x", b), KV: map[string]string{}, Cache: map[string]string{}, Since: time.Now()}
}

func (g *Guest) clone() *Guest {
	return &Guest{RunID: g.RunID, KV: maps.Clone(g.KV), Cache: maps.Clone(g.Cache), Since: g.Since}
}

// Private is in every server message. No diagnostic, state or log may show it.
const Private = "private-server-detail"

// Faults are switched on by tests. The zero value is a healthy cluster.
type Faults struct {
	ReadyAfter       int           // Gets before an object settles
	FailGets         int           // Unavailable answers to the next Gets
	FailImages       string        // images containing this fail asynchronously
	NeverReady       bool          // disks never settle
	NoLeader         int           // next writes refused with typed NoLeader, not executed
	LoseCreate       bool          // next create commits after CommitDelay, reply is lost
	CommitDelay      time.Duration //
	WorkerDead       bool          // stop never reaches Phase STOPPED, Remove is allowed
	NoRoom           bool          // Machine.Create answers ResourceExhausted/NoRoom
	ShareForkMemory  bool          // broken isolation: fork and source share guest memory
	RestartFork      bool          // broken continuity: the fork boots afresh
	LeakDisks        bool          // Disk.Remove answers success, the disk stays
	StopSourceOnFork bool          // the source dies when the fork is made
	RestartSource    bool          // broken capture: the source boots afresh
	Key              string        // the only API key that is accepted, any if empty
	ShareForkDisk    bool          // broken isolation: a copied disk shares its files
	Hang             string        // calls whose method ends so are executed, never answered
	Deny             codes.Code    // every call is refused with this code
	BareNotFound     bool          // Get answers NotFound without detail, as a proxy may
	StaleGets        int           // next Gets say NoSuch for objects that exist
	BusyDisk         int           // next Copy calls are refused with DiskNotLetGo
	StrayOnRead      bool          // a read creates an object, as a broken plan would
	KeepSize         bool          // Grow answers the new size and does not keep it
	WorkersSlow      bool          // stop takes effect only after a refused Remove
}

type Server struct {
	sync.Mutex
	Faults   Faults
	Networks map[string]*v.Network
	Disks    map[string]*v.Disk
	Machines map[string]*c.Placed
	Points   map[string]*v.Point
	Guests   map[string]*Guest
	Files    map[string]map[string]string // disk ID to path to content
	captured map[string]*Guest
	polls    map[string]int
	Writes   []string
	seq      int
	grpc     *grpc.Server
}

func New() *Server {
	return &Server{Networks: map[string]*v.Network{}, Disks: map[string]*v.Disk{}, Machines: map[string]*c.Placed{},
		Points: map[string]*v.Point{}, Guests: map[string]*Guest{}, Files: map[string]map[string]string{}, captured: map[string]*Guest{}, polls: map[string]int{}}
}

func (s *Server) Listen(host string) error {
	l, err := net.Listen("tcp", net.JoinHostPort(host, "7400"))
	if err != nil {
		return err
	}
	s.grpc = grpc.NewServer(grpc.UnaryInterceptor(s.intercept))
	n.RegisterNetworkServer(s.grpc, networks{Server: s})
	d.RegisterDiskServer(s.grpc, disks{Server: s})
	m.RegisterMachineServer(s.grpc, machines{Server: s})
	p.RegisterPointServer(s.grpc, points{Server: s})
	go s.grpc.Serve(l)
	return nil
}

func (s *Server) Close() { s.grpc.Stop() }

// Count is the number of objects of any kind on the server.
func (s *Server) Count() int {
	s.Lock()
	defer s.Unlock()
	return len(s.Networks) + len(s.Disks) + len(s.Machines) + len(s.Points)
}

func (s *Server) WriteCount(suffix string) int {
	s.Lock()
	defer s.Unlock()
	k := 0
	for _, w := range s.Writes {
		if strings.HasSuffix(w, suffix) {
			k++
		}
	}
	return k
}

func fail(code codes.Code, why string, detail proto.Message) error {
	st := status.New(code, Private+": "+why)
	if detail != nil {
		st, _ = st.WithDetails(protoadapt.MessageV1Of(detail))
	}
	return st.Err()
}

func (s *Server) intercept(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	s.Lock()
	read := strings.HasSuffix(info.FullMethod, "/Get") || strings.HasSuffix(info.FullMethod, "/List")
	if s.Faults.Deny != codes.OK {
		defer s.Unlock()
		return nil, fail(s.Faults.Deny, "refused", nil)
	}
	if md, _ := metadata.FromIncomingContext(ctx); s.Faults.Key != "" && !slices.Equal(md.Get("authorization"), []string{"Bearer " + s.Faults.Key}) {
		defer s.Unlock()
		return nil, fail(codes.PermissionDenied, "unproven", nil)
	}
	if strings.HasSuffix(info.FullMethod, "/Get") && s.Faults.BareNotFound {
		defer s.Unlock()
		return nil, fail(codes.NotFound, "no route", nil)
	}
	if read && s.Faults.StrayOnRead {
		o := &v.Network{Id: s.id("stray"), Name: "stray"}
		s.Networks[o.Id] = o
		s.Faults.StrayOnRead = false
	}
	if strings.HasSuffix(info.FullMethod, "/Get") && s.Faults.FailGets > 0 {
		s.Faults.FailGets--
		s.Unlock()
		return nil, fail(codes.Unavailable, "connection reset", nil)
	}
	if !read && s.Faults.NoLeader > 0 {
		s.Faults.NoLeader--
		s.Unlock()
		// control/bin/src/failure.rs: no_leader. Nothing was proposed.
		return nil, fail(codes.Unavailable, "no control node is leading right now", &c.NoLeader{})
	}
	if !read {
		s.Writes = append(s.Writes, info.FullMethod)
	}
	if s.Faults.Hang != "" && strings.HasSuffix(info.FullMethod, s.Faults.Hang) {
		next(context.Background(), req)
		s.Unlock()
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	if s.Faults.LoseCreate && strings.HasSuffix(info.FullMethod, "/Create") {
		s.Faults.LoseCreate = false
		delay := s.Faults.CommitDelay
		s.Unlock()
		// failure.rs: outcome_unknown. The change is agreed a little later.
		go func() {
			time.Sleep(delay)
			s.Lock()
			defer s.Unlock()
			next(context.Background(), req)
		}()
		return nil, fail(codes.Unavailable, "the change may or may not have been made", &c.OutcomeUnknown{Why: Private})
	}
	defer s.Unlock()
	res, err := next(ctx, req)
	if err != nil {
		return nil, err
	}
	if o, ok := res.(interface{ GetId() string }); ok && s.Faults.StaleGets > 0 && strings.HasSuffix(info.FullMethod, "/Get") {
		s.Faults.StaleGets--
		return nil, gone(o)
	}
	return proto.Clone(res.(proto.Message)), nil
}

// gone is what a node answers that has not caught up with the leader yet.
func gone(o interface{ GetId() string }) error {
	var what proto.Message
	switch o.(type) {
	case *v.Network:
		what = &v.NoSuchNetwork{Network: o.GetId()}
	case *v.Disk:
		what = &v.NoSuchDisk{Disk: o.GetId()}
	case *c.Placed:
		what = &v.NoSuchMachine{Machine: o.GetId()}
	case *v.Point:
		what = &v.NoSuchPoint{Point: o.GetId()}
	}
	return fail(codes.NotFound, "no such object", what)
}

func (s *Server) id(kind string) string { s.seq++; return fmt.Sprintf("%s_%d", kind, s.seq) }

// settled counts polls so that readiness is observed asynchronously.
func (s *Server) settled(id string) bool {
	s.polls[id]++
	return s.polls[id] > s.Faults.ReadyAfter
}

func matching[T interface{ GetLabels() map[string]string }](all map[string]T, by *v.Matching) []T {
	var out []T
next:
	for _, o := range all {
		for k, x := range by.GetLabels() {
			if o.GetLabels()[k] != x {
				continue next
			}
		}
		out = append(out, o)
	}
	return out
}

// describe follows apply.rs: described, a given map replaces the one kept.
func describe(name *string, labels *map[string]string, by *v.Described) error {
	if by == nil {
		return nil
	}
	if len([]rune(by.GetName())) > 128 {
		return fail(codes.InvalidArgument, "over limit", &v.OverLimit{What: v.OverLimit_WHAT_NAME})
	}
	over := func(what v.OverLimit_What) error {
		return fail(codes.InvalidArgument, "over limit", &v.OverLimit{What: what})
	}
	if len(by.GetLabels().GetLabels()) > 64 {
		return over(v.OverLimit_WHAT_LABELS)
	}
	for k, x := range by.GetLabels().GetLabels() {
		if len([]rune(k)) > 63 {
			return over(v.OverLimit_WHAT_KEY)
		}
		if len([]rune(x)) > 255 {
			return over(v.OverLimit_WHAT_VALUE)
		}
	}
	if by.Name != nil {
		*name = *by.Name
	}
	if by.Labels != nil {
		*labels = maps.Clone(by.Labels.Labels)
	}
	return nil
}

type networks struct {
	n.UnimplementedNetworkServer
	*Server
}

func (s networks) at(id string) (*v.Network, error) {
	if o := s.Networks[id]; o != nil {
		return o, nil
	}
	return nil, fail(codes.NotFound, "no such network", &v.NoSuchNetwork{Network: id})
}
func (s networks) Create(_ context.Context, r *n.CreateRequest) (*v.Network, error) {
	if r.Range != nil {
		asked, err := netip.ParsePrefix(*r.Range)
		if err != nil {
			return nil, fail(codes.InvalidArgument, "not a range", nil)
		}
		for _, o := range s.Networks {
			if other, err := netip.ParsePrefix(o.GetRange()); err == nil && other.Overlaps(asked) {
				return nil, fail(codes.FailedPrecondition, "range taken", &v.RangeTaken{})
			}
		}
	}
	o := &v.Network{Id: s.id("net"), Range: r.Range}
	if err := describe(&o.Name, &o.Labels, r.Described); err != nil {
		return nil, err
	}
	s.Networks[o.Id] = o
	return o, nil
}
func (s networks) Get(_ context.Context, r *n.GetRequest) (*v.Network, error) { return s.at(r.Network) }
func (s networks) List(_ context.Context, r *n.ListRequest) (*n.ListAnswer, error) {
	return &n.ListAnswer{Networks: matching(s.Networks, r.Matching)}, nil
}
func (s networks) Update(_ context.Context, r *n.UpdateRequest) (*v.Network, error) {
	o, err := s.at(r.Network)
	if err == nil {
		err = describe(&o.Name, &o.Labels, r.Described)
	}
	return o, err
}
func (s networks) Remove(_ context.Context, r *n.RemoveRequest) (*n.RemoveAnswer, error) {
	if _, err := s.at(r.Network); err != nil {
		return nil, err
	}
	for _, vm := range s.Machines {
		for _, dev := range vm.Shape.Devices {
			if dev.GetNet().GetNetwork() == r.Network {
				return nil, fail(codes.FailedPrecondition, "machines still have nets", &v.NetworkInUse{Network: r.Network})
			}
		}
	}
	delete(s.Networks, r.Network)
	return &n.RemoveAnswer{Removed: r.Network}, nil
}

type disks struct {
	d.UnimplementedDiskServer
	*Server
}

func (s disks) at(id string) (*v.Disk, error) {
	if o := s.Disks[id]; o != nil {
		return o, nil
	}
	return nil, fail(codes.NotFound, "no such disk", &v.NoSuchDisk{Disk: id})
}
func (s disks) make(by *v.Described, size uint64) (*v.Disk, error) {
	o := &v.Disk{Id: s.id("dsk"), Size: size}
	if err := describe(&o.Name, &o.Labels, by); err != nil {
		return nil, err
	}
	s.Disks[o.Id] = o
	s.Files[o.Id] = map[string]string{}
	return o, nil
}
func (s disks) Create(_ context.Context, r *d.CreateRequest) (*v.Disk, error) {
	return s.make(r.Described, r.Size)
}
func (s disks) FromImage(_ context.Context, r *d.FromImageRequest) (*v.Disk, error) {
	// apply.rs: disk_from_image. The answer comes before the image is pulled,
	// so size is 0 and a bad reference only shows as Disk.failed later.
	o, err := s.make(r.Described, 0)
	if err == nil {
		o.Says = &v.ImageSays{Image: r.Image}
	}
	return o, err
}
func (s disks) Copy(_ context.Context, r *d.CopyRequest) (*v.Disk, error) {
	src, err := s.at(r.Disk)
	if err != nil {
		return nil, err
	}
	if !src.Ready {
		return nil, fail(codes.FailedPrecondition, "still being made", &v.NotReady{})
	}
	if s.Faults.BusyDisk > 0 {
		s.Faults.BusyDisk--
		return nil, fail(codes.FailedPrecondition, "not let go", &v.DiskNotLetGo{Disk: src.Id, Worker: "w1"})
	}
	o, err := s.make(r.Described, src.Size)
	if err == nil {
		o.Says = src.Says
		s.Files[o.Id] = maps.Clone(s.Files[src.Id])
		if s.Faults.ShareForkDisk {
			// Both guests end up on the very same files.
			for _, pt := range s.Points {
				if pt.Disks[0].Disk == src.Id {
					source := s.Machines[pt.Of].Shape.Devices[0].GetBlock().Disk
					s.Files[o.Id] = s.Files[source]
				}
			}
		}
	}
	return o, err
}
func (s disks) Get(_ context.Context, r *d.GetRequest) (*v.Disk, error) {
	o, err := s.at(r.Disk)
	if err != nil || o.Ready || o.Failed != nil || s.Faults.NeverReady {
		return o, err
	}
	if s.settled(o.Id) {
		if s.Faults.FailImages != "" && strings.Contains(o.GetSays().GetImage(), s.Faults.FailImages) {
			o.Failed = proto.String("the registry has no such image")
			return o, nil
		}
		o.Ready = true
		if o.Size == 0 {
			o.Size = 10 << 30
		}
	}
	return o, nil
}
func (s disks) List(_ context.Context, r *d.ListRequest) (*d.ListAnswer, error) {
	return &d.ListAnswer{Disks: matching(s.Disks, r.Matching)}, nil
}
func (s disks) Update(_ context.Context, r *d.UpdateRequest) (*v.Disk, error) {
	o, err := s.at(r.Disk)
	if err == nil {
		err = describe(&o.Name, &o.Labels, r.Described)
	}
	return o, err
}
func (s disks) Grow(_ context.Context, r *d.GrowRequest) (*v.Disk, error) {
	o, err := s.at(r.Disk)
	if err != nil {
		return nil, err
	}
	if r.Size < o.Size {
		return nil, fail(codes.InvalidArgument, "never smaller", &v.NotSmaller{Size: r.Size})
	}
	if s.Faults.KeepSize {
		answer := proto.Clone(o).(*v.Disk)
		answer.Size = r.Size
		return answer, nil
	}
	o.Size = r.Size
	return o, nil
}
func (s disks) Remove(_ context.Context, r *d.RemoveRequest) (*d.RemoveAnswer, error) {
	o, err := s.at(r.Disk)
	if err != nil {
		return nil, err
	}
	for _, vm := range s.Machines {
		if vm.Shape.Devices[0].GetBlock().Disk == r.Disk {
			return nil, fail(codes.FailedPrecondition, "a machine has the disk", &v.DiskInUse{Disk: r.Disk, Machine: vm.Id})
		}
	}
	if o.Frozen {
		return nil, fail(codes.FailedPrecondition, "a point still has the disk", &v.DiskHeld{Disk: r.Disk})
	}
	if !s.Faults.LeakDisks {
		delete(s.Disks, r.Disk)
	}
	return &d.RemoveAnswer{Removed: r.Disk}, nil
}

type machines struct {
	m.UnimplementedMachineServer
	*Server
}

func (s machines) at(id string) (*c.Placed, error) {
	if o := s.Machines[id]; o != nil {
		return o, nil
	}
	return nil, fail(codes.NotFound, "no such machine", &v.NoSuchMachine{Machine: id})
}

// Stepped follows apply.rs: stepped. The maximum is rounded down to the last
// whole 128 MiB step above the starting memory.
func Stepped(memory, most uint64) uint64 {
	if most < memory {
		return most
	}
	return memory + (most-memory)/step*step
}

func (s machines) Create(_ context.Context, r *m.CreateRequest) (*c.Placed, error) {
	if s.Faults.NoRoom {
		return nil, fail(codes.ResourceExhausted, "no worker has room for the machine", &v.NoRoom{})
	}
	o := &c.Placed{Id: s.id("mch"), Phase: v.Phase_PHASE_STOPPED, Wanted: v.Phase_PHASE_RUNNING, On: proto.String("w1")}
	if err := describe(&o.Name, &o.Labels, r.Described); err != nil {
		return nil, err
	}
	var disk string
	guest := newGuest()
	if from := r.Start.GetOci(); from != nil {
		disk = from.Disk
		z := from.Size
		most := &v.Most{Cpus: z.Cpus, Memory: z.Memory}
		if z.Most != nil {
			if z.Most.Cpus != nil {
				most.Cpus = *z.Most.Cpus
			}
			if z.Most.Memory != nil {
				most.Memory = Stepped(z.Memory, *z.Most.Memory)
			}
		}
		o.Shape = &v.Shape{Cpus: z.Cpus, Memory: z.Memory, Most: most}
	} else {
		from := r.Start.GetPoint()
		pt := s.Points[from.GetPoint()]
		if pt == nil {
			return nil, fail(codes.NotFound, "no such point", &v.NoSuchPoint{Point: from.GetPoint()})
		}
		disk = from.Disk
		o.Shape = proto.Clone(pt.Shape).(*v.Shape)
		kept := s.captured[pt.Id]
		switch {
		case s.Faults.RestartFork:
		case s.Faults.ShareForkMemory:
			guest = s.Guests[pt.Of]
		default:
			guest = kept.clone()
		}
		if s.Faults.StopSourceOnFork {
			s.Machines[pt.Of].Phase, s.Machines[pt.Of].Wanted = v.Phase_PHASE_STOPPED, v.Phase_PHASE_STOPPED
		}
	}
	boot := s.Disks[disk]
	if boot == nil {
		return nil, fail(codes.NotFound, "no such disk", &v.NoSuchDisk{Disk: disk})
	}
	if boot.Frozen || !boot.Ready {
		return nil, fail(codes.FailedPrecondition, "disk not usable", &v.DiskFrozen{Disk: disk})
	}
	for _, other := range s.Machines {
		if other.Shape.Devices[0].GetBlock().Disk == disk {
			return nil, fail(codes.FailedPrecondition, "a machine has the disk", &v.DiskInUse{Disk: disk, Machine: other.Id})
		}
	}
	devices := []*v.Device{{Kind: &v.Device_Block{Block: &v.BlockDevice{Name: "boot", Disk: disk}}}}
	for _, dev := range r.Devices {
		dev = proto.Clone(dev).(*v.Device)
		if net := dev.GetNet(); net != nil {
			net.Address = proto.String(fmt.Sprintf("10.0.0.%d", s.seq+2))
		}
		devices = append(devices, dev)
	}
	o.Shape.Devices = devices
	s.Machines[o.Id] = o
	s.Guests[o.Id] = guest
	return o, nil
}
func (s machines) Get(_ context.Context, r *m.GetRequest) (*c.Placed, error) {
	o, err := s.at(r.Machine)
	if err != nil || o.Phase == o.Wanted || o.Wanted == v.Phase_PHASE_STOPPED && (s.Faults.WorkerDead || s.Faults.WorkersSlow) {
		return o, err
	}
	if s.settled(o.Id + o.Wanted.String()) {
		o.Phase = o.Wanted
	}
	return o, nil
}
func (s machines) List(_ context.Context, r *m.ListRequest) (*m.ListAnswer, error) {
	return &m.ListAnswer{Machines: matching(s.Machines, r.Matching)}, nil
}
func (s machines) Update(_ context.Context, r *m.UpdateRequest) (*c.Placed, error) {
	o, err := s.at(r.Machine)
	if err == nil {
		err = describe(&o.Name, &o.Labels, r.Described)
	}
	return o, err
}
func (s machines) Resize(_ context.Context, r *m.ResizeRequest) (*c.Placed, error) {
	o, err := s.at(r.Machine)
	if err != nil {
		return nil, err
	}
	if o.Phase != v.Phase_PHASE_RUNNING || o.Wanted != o.Phase {
		return nil, fail(codes.FailedPrecondition, "wrong phase", &v.WrongPhase{Phase: o.Phase})
	}
	cpus, memory := o.Shape.Cpus, o.Shape.Memory
	if r.Cpus != nil {
		cpus = *r.Cpus
	}
	if r.Memory != nil {
		memory = *r.Memory
	}
	if cpus > o.Shape.Most.Cpus || memory > o.Shape.Most.Memory {
		return nil, fail(codes.InvalidArgument, "more than the machine can be grown to", &v.OverMost{Most: o.Shape.Most})
	}
	if off := (int64(memory) - int64(o.Shape.Memory)) % step; off != 0 {
		return nil, fail(codes.InvalidArgument, "a running machine's memory changes in steps of 128 MiB", &v.NotAStep{Below: uint64(int64(memory) - (off+step)%step)})
	}
	o.Shape.Cpus, o.Shape.Memory = cpus, memory
	return o, nil
}
func (s machines) Stop(_ context.Context, r *m.StopRequest) (*c.Wanted, error) {
	o, err := s.at(r.Machine)
	if err != nil {
		return nil, err
	}
	o.Wanted = v.Phase_PHASE_STOPPED
	return &c.Wanted{Machine: o.Id, Wanted: o.Wanted}, nil
}
func (s machines) Remove(_ context.Context, r *m.RemoveRequest) (*m.RemoveAnswer, error) {
	o, err := s.at(r.Machine)
	if err != nil {
		return nil, err
	}
	// apply.rs: remove_machine. Only a live worker has to confirm the phase.
	if o.Wanted != v.Phase_PHASE_STOPPED || o.Phase != o.Wanted && !s.Faults.WorkerDead {
		s.Faults.WorkersSlow = false
		return nil, fail(codes.FailedPrecondition, "wrong phase", &v.WrongPhase{Phase: o.Phase})
	}
	delete(s.Machines, o.Id)
	delete(s.Guests, o.Id)
	return &m.RemoveAnswer{Removed: o.Id}, nil
}
func (s machines) Capture(_ context.Context, r *m.CaptureRequest) (*v.Point, error) {
	vm, err := s.at(r.Machine)
	if err != nil {
		return nil, err
	}
	if vm.Phase != vm.Wanted || vm.Phase == v.Phase_PHASE_STOPPED {
		return nil, fail(codes.FailedPrecondition, "wrong phase", &v.WrongPhase{Phase: vm.Phase})
	}
	src := s.Disks[vm.Shape.Devices[0].GetBlock().Disk]
	// apply.rs: capture. Frozen disks get Described::default(): no labels at all.
	frozen := &v.Disk{Id: s.id("dsk"), Size: src.Size, Frozen: true}
	o := &v.Point{Id: s.id("pnt"), Of: vm.Id, Shape: proto.Clone(vm.Shape).(*v.Shape), Disks: []*v.PointDisk{{Name: "boot", Disk: frozen.Id}}}
	if err := describe(&o.Name, &o.Labels, r.Described); err != nil {
		return nil, err
	}
	s.Disks[frozen.Id], s.Points[o.Id] = frozen, o
	s.Files[frozen.Id] = maps.Clone(s.Files[src.Id])
	s.captured[o.Id] = s.Guests[vm.Id].clone()
	if s.Faults.RestartSource {
		s.Guests[vm.Id] = newGuest()
	}
	return o, nil
}

type points struct {
	p.UnimplementedPointServer
	*Server
}

func (s points) at(id string) (*v.Point, error) {
	if o := s.Points[id]; o != nil {
		return o, nil
	}
	return nil, fail(codes.NotFound, "no such point", &v.NoSuchPoint{Point: id})
}
func (s points) Get(_ context.Context, r *p.GetRequest) (*v.Point, error) {
	o, err := s.at(r.Point)
	if err == nil && !o.Ready && s.settled(o.Id) {
		o.Ready = true
		for _, x := range o.Disks {
			s.Disks[x.Disk].Ready = true
		}
	}
	return o, err
}
func (s points) List(_ context.Context, r *p.ListRequest) (*p.ListAnswer, error) {
	return &p.ListAnswer{Points: matching(s.Points, r.Matching)}, nil
}
func (s points) Update(_ context.Context, r *p.UpdateRequest) (*v.Point, error) {
	o, err := s.at(r.Point)
	if err == nil {
		err = describe(&o.Name, &o.Labels, r.Described)
	}
	return o, err
}
func (s points) Remove(_ context.Context, r *p.RemoveRequest) (*p.RemoveAnswer, error) {
	o, err := s.at(r.Point)
	if err != nil {
		return nil, err
	}
	for _, x := range o.Disks {
		if !s.Faults.LeakDisks {
			delete(s.Disks, x.Disk)
		}
	}
	delete(s.Points, o.Id)
	return &p.RemoveAnswer{Removed: o.Id}, nil
}
