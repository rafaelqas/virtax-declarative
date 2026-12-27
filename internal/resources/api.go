package resources

import (
	"context"
	"errors"
	"maps"
	"math"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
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

type object interface {
	GetId() string
	GetName() string
	GetLabels() map[string]string
}

func (r *managed) get(ctx context.Context, id string) (object, error) {
	switch r.kind {
	case "network":
		return r.Network.Get(ctx, &n.GetRequest{Network: id})
	case "disk":
		return r.Disk.Get(ctx, &d.GetRequest{Disk: id})
	case "machine":
		return r.Machine.Get(ctx, &m.GetRequest{Machine: id})
	default:
		return r.Point.Get(ctx, &p.GetRequest{Point: id})
	}
}

func objects[T object](xs []T) []object {
	out := make([]object, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func (r *managed) find(ctx context.Context, key string) ([]object, error) {
	match := &v.Matching{Labels: map[string]string{stackLabel: r.Stack, keyLabel: key}}
	switch r.kind {
	case "network":
		x, e := r.Network.List(ctx, &n.ListRequest{Matching: match})
		return objects(x.GetNetworks()), e
	case "disk":
		x, e := r.Disk.List(ctx, &d.ListRequest{Matching: match})
		return objects(x.GetDisks()), e
	case "machine":
		x, e := r.Machine.List(ctx, &m.ListRequest{Matching: match})
		return objects(x.GetMachines()), e
	default:
		x, e := r.Point.List(ctx, &p.ListRequest{Matching: match})
		return objects(x.GetPoints()), e
	}
}

func (r *managed) description(b *Common) *v.Described {
	labels := map[string]string{}
	for k, x := range b.Labels.Elements() {
		labels[k] = x.(types.String).ValueString()
	}
	labels[stackLabel] = r.Stack
	labels[keyLabel] = b.Key.ValueString()
	if b.Creation.ValueString() != "" {
		labels[creationLabel] = b.Creation.ValueString()
	}
	return &v.Described{Name: b.Name.ValueStringPointer(), Labels: &v.Labels{Labels: labels}}
}

func number(n types.Int64, fallback int64) int64 {
	if n.IsUnknown() || n.IsNull() {
		return fallback
	}
	return n.ValueInt64()
}

func machineRequest(x *machineModel, desc *v.Described) *m.CreateRequest {
	req := &m.CreateRequest{Described: desc, Start: &v.Start{}}
	if !x.Point.IsNull() {
		req.Start.From = &v.Start_Point{Point: &v.FromPoint{Point: x.Point.ValueString(), Disk: x.Disk.ValueString()}}
	} else {
		size := &v.Size{Cpus: uint32(number(x.CPUs, 1)), Memory: uint64(number(x.Memory, defaultMemory))}
		if x.MaxCPUs.ValueInt64() > 0 || x.MaxMemory.ValueInt64() > 0 {
			size.Most = &v.MostGiven{}
			if x.MaxCPUs.ValueInt64() > 0 {
				size.Most.Cpus = proto.Uint32(uint32(x.MaxCPUs.ValueInt64()))
			}
			if x.MaxMemory.ValueInt64() > 0 {
				size.Most.Memory = proto.Uint64(uint64(x.MaxMemory.ValueInt64()))
			}
		}
		req.Start.From = &v.Start_Oci{Oci: &v.FromOci{Disk: x.Disk.ValueString(), Size: size}}
	}
	if !x.Network.IsNull() {
		net := &v.NetDevice{Name: "eth0", Network: x.Network.ValueString(), Egress: &v.Egress{Egress: &v.Egress_Everything{Everything: false}}}
		req.Devices = []*v.Device{{Kind: &v.Device_Net{Net: net}}}
	}
	return req
}

func (r *managed) issueCreate(ctx context.Context, data model) (object, error) {
	desc := r.description(data.base())
	switch x := data.(type) {
	case *networkModel:
		return r.Network.Create(ctx, &n.CreateRequest{Described: desc, Range: x.Range.ValueStringPointer()})
	case *diskModel:
		if x.sources() != 1 {
			return nil, status.Error(codes.InvalidArgument, "source")
		}
		if x.Empty.ValueBool() {
			return r.Disk.Create(ctx, &d.CreateRequest{Described: desc, Size: uint64(x.Size.ValueInt64())})
		}
		if !x.Image.IsNull() {
			return r.Disk.FromImage(ctx, &d.FromImageRequest{Described: desc, Image: x.Image.ValueString()})
		}
		return r.Disk.Copy(ctx, &d.CopyRequest{Described: desc, Disk: x.Copy.ValueString()})
	case *machineModel:
		return r.Machine.Create(ctx, machineRequest(x, desc))
	case *pointModel:
		return r.Machine.Capture(ctx, &m.CaptureRequest{Machine: x.Machine.ValueString(), Described: desc})
	}
	panic("unregistered resource")
}

func (r *managed) rename(ctx context.Context, b *Common) error {
	id, desc := b.ID.ValueString(), r.description(b)
	var err error
	switch r.kind {
	case "network":
		_, err = r.Network.Update(ctx, &n.UpdateRequest{Network: id, Described: desc})
	case "disk":
		_, err = r.Disk.Update(ctx, &d.UpdateRequest{Disk: id, Described: desc})
	case "machine":
		_, err = r.Machine.Update(ctx, &m.UpdateRequest{Machine: id, Described: desc})
	case "point":
		_, err = r.Point.Update(ctx, &p.UpdateRequest{Point: id, Described: desc})
	}
	return err
}

func (r *managed) remove(ctx context.Context, id string) error {
	var err error
	switch r.kind {
	case "network":
		_, err = r.Network.Remove(ctx, &n.RemoveRequest{Network: id})
	case "disk":
		_, err = r.Disk.Remove(ctx, &d.RemoveRequest{Disk: id})
	case "machine":
		_, err = r.Machine.Remove(ctx, &m.RemoveRequest{Machine: id})
	case "point":
		_, err = r.Point.Remove(ctx, &p.RemoveRequest{Point: id})
	}
	return err
}

func stringMap(labels map[string]string) types.Map {
	items := map[string]attr.Value{}
	for k, x := range labels {
		items[k] = types.StringValue(x)
	}
	return types.MapValueMust(types.StringType, items)
}

// Only allowlisted fields enter state. Never serialize Inside, image environment or failure text.
func observe(data model, o object) error {
	b := data.base()
	b.ID = types.StringValue(o.GetId())
	b.Name = types.StringValue(o.GetName())
	labels := maps.Clone(o.GetLabels())
	b.Key = types.StringValue(labels[keyLabel])
	b.Creation = types.StringValue(labels[creationLabel])
	delete(labels, stackLabel)
	delete(labels, keyLabel)
	delete(labels, creationLabel)
	b.Labels = stringMap(labels)
	switch x := data.(type) {
	case *networkModel:
		net := o.(*v.Network)
		if net.Extern != nil {
			return errors.New("externally connected networks are outside this provider's scope")
		}
		x.Range = types.StringPointerValue(net.Range)
	case *diskModel:
		disk := o.(*v.Disk)
		if disk.Frozen {
			return errors.New("frozen disks belong to a Point and cannot be managed independently")
		}
		if disk.Size > math.MaxInt64 {
			return errors.New("capacity exceeds signed 64-bit range")
		}
		x.Size = types.Int64Value(int64(disk.Size))
		x.Ready = types.BoolValue(disk.Ready)
	case *machineModel:
		vm := o.(*c.Placed)
		shape := vm.GetShape()
		if shape == nil || shape.GetKind() != v.Kind_KIND_OCI && x.Point.IsNull() {
			return errors.New("expected an OCI or Point machine with a shape")
		}
		x.CPUs = types.Int64Value(int64(shape.Cpus))
		x.Memory = types.Int64Value(int64(shape.Memory))
		x.MaxCPUs = types.Int64Value(int64(shape.Most.GetCpus()))
		x.MaxMemory = types.Int64Value(int64(shape.Most.GetMemory()))
		x.Phase = types.StringValue(vm.Phase.String())
		// Placed.from is the NEXT resume target. It disappears after first
		// boot and may refer to hibernation. Keep point_id as creation input.
		x.Network = types.StringNull()
		x.Disk = types.StringNull()
		x.Address = types.StringNull()
		for _, device := range shape.Devices {
			if block := device.GetBlock(); block.GetName() == "boot" {
				x.Disk = types.StringValue(block.Disk)
			}
			if net := device.GetNet(); net.GetName() == "eth0" {
				x.Network = types.StringValue(net.Network)
				x.Address = types.StringPointerValue(net.Address)
			}
		}
		if x.Disk.IsNull() {
			return errors.New("machine has no boot device")
		}
	case *pointModel:
		pt := o.(*v.Point)
		x.Machine = types.StringValue(pt.Of)
		x.Ready = types.BoolValue(pt.Ready)
		disks := map[string]string{}
		for _, disk := range pt.Disks {
			disks[disk.Name] = disk.Disk
		}
		x.Disks = stringMap(disks)
	}
	return nil
}

// wait polls until the object settles. The object is known to exist, so a
// control plane that does not answer for a while is no reason to give up on it.
// It returns the latest state it saw together with any error.
func (r *managed) wait(ctx context.Context, b *Common, stopping bool) (object, error) {
	var latest object
	visible := time.Now().Add(leaderWait)
	for {
		o, err := r.checked(ctx, b)
		switch {
		case err == nil:
			latest = o
			ready, err := settled(o, stopping)
			if ready || err != nil {
				return o, err
			}
		case ctx.Err() != nil:
			return latest, ctx.Err()
		case unavailable(err):
		case latest == nil && !stopping && r.missing(err, b.ID.ValueString()) && time.Now().Before(visible):
			// The node that answers has not caught up with the create yet.
		default:
			return latest, err
		}
		if err := pause(ctx, 500*time.Millisecond); err != nil {
			return latest, err
		}
	}
}

func settled(o object, stopping bool) (bool, error) {
	switch x := o.(type) {
	case *v.Disk:
		if x.Failed != nil || x.Doubtful != nil {
			return false, errors.New("Virtax could not make this disk, or cannot vouch for it. For an image, check its name and tag, that the cluster can reach the registry, and the CPU architecture. vx disk get shows the server's reason")
		}
		return x.Ready, nil
	case *v.Point:
		if x.Failed != nil || x.Doubtful != nil {
			return false, errors.New("Point failed or is doubtful, vx point get shows the server's reason")
		}
		return x.Ready, nil
	case *c.Placed:
		goal := v.Phase_PHASE_RUNNING
		if stopping {
			goal = v.Phase_PHASE_STOPPED
		}
		if !stopping && x.Wanted == v.Phase_PHASE_STOPPED {
			return false, errors.New("the machine stopped before it was seen running. Its command may have exited: use a long-running image, or read its output with vx")
		}
		return x.Phase == goal && x.Wanted == goal, nil
	}
	return true, nil
}
