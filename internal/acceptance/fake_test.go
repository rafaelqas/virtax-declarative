// This in-memory gRPC double tests the provider protocol. It runs no guests.
package acceptance

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	c "virtax-declarative/internal/proto/cluster"
	d "virtax-declarative/internal/proto/control/disk"
	m "virtax-declarative/internal/proto/control/machine"
	n "virtax-declarative/internal/proto/control/network"
	p "virtax-declarative/internal/proto/control/point"
	v "virtax-declarative/internal/proto/machine"
)

type fake struct {
	sync.Mutex
	networks map[string]*v.Network
	disks    map[string]*v.Disk
	machines map[string]*c.Placed
	points   map[string]*v.Point
	origins  map[string]string
	writes   []string
	fail     codes.Code
	seq      int
}

func (f *fake) intercept(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	f.Lock()
	defer f.Unlock()
	if f.fail != codes.OK {
		return nil, status.Error(f.fail, "private-server-detail")
	}
	if !strings.HasSuffix(info.FullMethod, "/Get") && !strings.HasSuffix(info.FullMethod, "/List") {
		f.writes = append(f.writes, info.FullMethod)
	}
	res, err := next(ctx, req)
	if err == nil {
		return proto.Clone(res.(proto.Message)), nil
	}
	return nil, err
}

func (f *fake) id(kind string) string { f.seq++; return fmt.Sprintf("%s_%d", kind, f.seq) }
func (f *fake) count() int            { f.Lock(); defer f.Unlock(); return len(f.writes) }
func found[T any](o *T) (*T, error) {
	if o == nil {
		return nil, status.Error(codes.NotFound, "missing")
	}
	return o, nil
}

func matching[T interface{ GetLabels() map[string]string }](all map[string]T, match *v.Matching) []T {
	var result []T
	for _, o := range all {
		ok := true
		for k, x := range match.Labels {
			if o.GetLabels()[k] != x {
				ok = false
			}
		}
		if ok {
			result = append(result, o)
		}
	}
	return result
}

type networks struct {
	n.UnimplementedNetworkServer
	*fake
}

func (s networks) Create(_ context.Context, r *n.CreateRequest) (*v.Network, error) {
	if r.Extern != nil {
		return nil, status.Error(codes.InvalidArgument, "external")
	}
	o := &v.Network{Id: s.id("net"), Name: r.Described.GetName(), Labels: r.Described.Labels.Labels, Range: r.Range}
	s.networks[o.Id] = o
	return o, nil
}

func (s networks) Get(_ context.Context, r *n.GetRequest) (*v.Network, error) {
	return found(s.networks[r.Network])
}

func (s networks) List(_ context.Context, r *n.ListRequest) (*n.ListAnswer, error) {
	return &n.ListAnswer{Networks: matching(s.networks, r.Matching)}, nil
}

func (s networks) Update(_ context.Context, r *n.UpdateRequest) (*v.Network, error) {
	o := s.networks[r.Network]
	o.Name = r.Described.GetName()
	o.Labels = r.Described.Labels.Labels
	return o, nil
}

func (s networks) Remove(_ context.Context, r *n.RemoveRequest) (*n.RemoveAnswer, error) {
	if len(s.machines) > 0 {
		return nil, status.Error(codes.FailedPrecondition, "in use")
	}
	delete(s.networks, r.Network)
	return &n.RemoveAnswer{Removed: r.Network}, nil
}

type disks struct {
	d.UnimplementedDiskServer
	*fake
}

func (s disks) makeDisk(desc *v.Described, size uint64) *v.Disk {
	o := &v.Disk{Id: s.id("dsk"), Name: desc.GetName(), Labels: desc.Labels.Labels, Size: size, Ready: true}
	s.disks[o.Id] = o
	return o
}

func (s disks) Create(_ context.Context, r *d.CreateRequest) (*v.Disk, error) {
	return s.makeDisk(r.Described, r.Size), nil
}

func (s disks) FromImage(_ context.Context, r *d.FromImageRequest) (*v.Disk, error) {
	if r.Image == "" {
		return nil, status.Error(codes.InvalidArgument, "image")
	}
	return s.makeDisk(r.Described, 10<<30), nil
}

func (s disks) Copy(_ context.Context, r *d.CopyRequest) (*v.Disk, error) {
	if !s.disks[r.Disk].GetFrozen() {
		return nil, status.Error(codes.InvalidArgument, "expected Point boot")
	}
	return s.makeDisk(r.Described, s.disks[r.Disk].Size), nil
}

func (s disks) Get(_ context.Context, r *d.GetRequest) (*v.Disk, error) {
	return found(s.disks[r.Disk])
}

func (s disks) List(_ context.Context, r *d.ListRequest) (*d.ListAnswer, error) {
	return &d.ListAnswer{Disks: matching(s.disks, r.Matching)}, nil
}

func (s disks) Grow(_ context.Context, r *d.GrowRequest) (*v.Disk, error) {
	o := s.disks[r.Disk]
	if o.Size >= r.Size {
		return nil, status.Error(codes.InvalidArgument, "shrink")
	}
	o.Size = r.Size
	return o, nil
}

func (s disks) Remove(_ context.Context, r *d.RemoveRequest) (*d.RemoveAnswer, error) {
	for _, vm := range s.machines {
		if vm.Shape.Devices[0].GetBlock().Disk == r.Disk {
			return nil, status.Error(codes.FailedPrecondition, "in use")
		}
	}
	if s.disks[r.Disk].Frozen {
		return nil, status.Error(codes.FailedPrecondition, "frozen")
	}
	delete(s.disks, r.Disk)
	return &d.RemoveAnswer{Removed: r.Disk}, nil
}

type machines struct {
	m.UnimplementedMachineServer
	*fake
}

func (s machines) Create(_ context.Context, r *m.CreateRequest) (*c.Placed, error) {
	net := r.Devices[0].GetNet()
	if net.Name != "eth0" || s.networks[net.Network] == nil || net.Egress == nil || net.Egress.GetEverything() {
		return nil, status.Error(codes.InvalidArgument, "network")
	}
	o := &c.Placed{Id: s.id("mch"), Name: r.Described.GetName(), Labels: r.Described.Labels.Labels, Phase: v.Phase_PHASE_RUNNING, Wanted: v.Phase_PHASE_RUNNING}
	var disk string
	if from := r.Start.GetOci(); from != nil {
		disk = from.Disk
		z := from.Size
		o.Shape = &v.Shape{Cpus: z.Cpus, Memory: z.Memory, Most: &v.Most{Cpus: max(z.Cpus, z.Most.GetCpus()), Memory: max(z.Memory, z.Most.GetMemory())}}
	} else {
		from := r.Start.GetPoint()
		disk = from.Disk
		// The machine is running, so Placed.from is already clear.
		if s.origins == nil {
			s.origins = map[string]string{}
		}
		s.origins[o.Id] = from.Point
		o.Shape = proto.Clone(s.points[from.Point].Shape).(*v.Shape)
	}
	if s.disks[disk] == nil || s.disks[disk].Frozen {
		return nil, status.Error(codes.InvalidArgument, "bad boot")
	}
	for _, other := range s.machines {
		if other.Shape.Devices[0].GetBlock().Disk == disk {
			return nil, status.Error(codes.InvalidArgument, "shared boot")
		}
	}
	o.Shape.Devices = []*v.Device{{Kind: &v.Device_Block{Block: &v.BlockDevice{Name: "boot", Disk: disk}}}, r.Devices[0]}
	s.machines[o.Id] = o
	return o, nil
}

func (s machines) Get(_ context.Context, r *m.GetRequest) (*c.Placed, error) {
	return found(s.machines[r.Machine])
}

func (s machines) List(_ context.Context, r *m.ListRequest) (*m.ListAnswer, error) {
	return &m.ListAnswer{Machines: matching(s.machines, r.Matching)}, nil
}

func (s machines) Resize(_ context.Context, r *m.ResizeRequest) (*c.Placed, error) {
	o := s.machines[r.Machine]
	if r.Cpus != nil {
		o.Shape.Cpus = *r.Cpus
	}
	if r.Memory != nil {
		o.Shape.Memory = *r.Memory
	}
	return o, nil
}

func (s machines) Stop(_ context.Context, r *m.StopRequest) (*c.Wanted, error) {
	if r.GetForce() {
		return nil, status.Error(codes.InvalidArgument, "forced")
	}
	o := s.machines[r.Machine]
	o.Phase = v.Phase_PHASE_STOPPED
	o.Wanted = o.Phase
	return &c.Wanted{Machine: o.Id}, nil
}

func (s machines) Remove(_ context.Context, r *m.RemoveRequest) (*m.RemoveAnswer, error) {
	o := s.machines[r.Machine]
	if o.Phase != v.Phase_PHASE_STOPPED {
		return nil, status.Error(codes.FailedPrecondition, "running")
	}
	delete(s.machines, o.Id)
	return &m.RemoveAnswer{Removed: o.Id, Left: []string{o.Shape.Devices[0].GetBlock().Disk}}, nil
}

func (s machines) Capture(_ context.Context, r *m.CaptureRequest) (*v.Point, error) {
	vm := s.machines[r.Machine]
	frozen := &v.Disk{Id: s.id("frozen"), Size: 10 << 30, Frozen: true, Ready: true}
	s.disks[frozen.Id] = frozen
	o := &v.Point{Id: s.id("pnt"), Of: vm.Id, Shape: proto.Clone(vm.Shape).(*v.Shape), Name: r.Described.GetName(), Labels: maps.Clone(r.Described.Labels.Labels), Ready: true, Disks: []*v.PointDisk{{Name: "boot", Disk: frozen.Id}}}
	s.points[o.Id] = o
	return o, nil
}

type points struct {
	p.UnimplementedPointServer
	*fake
}

func (s points) Get(_ context.Context, r *p.GetRequest) (*v.Point, error) {
	return found(s.points[r.Point])
}

func (s points) List(_ context.Context, r *p.ListRequest) (*p.ListAnswer, error) {
	return &p.ListAnswer{Points: matching(s.points, r.Matching)}, nil
}

func (s points) Remove(_ context.Context, r *p.RemoveRequest) (*p.RemoveAnswer, error) {
	for _, vm := range s.machines {
		if s.origins[vm.Id] == r.Point {
			return nil, status.Error(codes.FailedPrecondition, "unexpected order")
		}
	}
	delete(s.disks, s.points[r.Point].Disks[0].Disk)
	delete(s.points, r.Point)
	return &p.RemoveAnswer{Removed: r.Point}, nil
}
