package resources

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	c "virtax-declarative/internal/proto/cluster"
	d "virtax-declarative/internal/proto/control/disk"
	m "virtax-declarative/internal/proto/control/machine"
	v "virtax-declarative/internal/proto/machine"
)

var ownership = errors.New("ownership mismatch: check the ID and stack_id, resource_key and creation_id labels before continuing")

// Never pass server-controlled strings or raw transport errors to diagnostics.
func safe(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errors.New("operation timed out or was canceled, refresh state before retrying")
	}
	if s, ok := status.FromError(err); ok {
		hint := "inspect the object and refresh state before retrying"
		switch s.Code() {
		case codes.PermissionDenied, codes.Unauthenticated:
			hint = "check VIRTAX_API_KEY and cluster permissions"
		case codes.Unavailable, codes.DeadlineExceeded:
			hint = "check VIRTAX_API, TLS and timeout, then refresh"
		case codes.FailedPrecondition:
			hint = "check dependencies, machine phase and resource limits"
		case codes.InvalidArgument:
			hint = "check names, sizes, source and references"
		}
		return fmt.Errorf("Virtax RPC %s: %s", s.Code(), hint)
	}
	return err
}

// A missing dependency reported as a detail must not evict a different object.
func (r *managed) missing(err error, id string) bool {
	if status.Code(err) != codes.NotFound {
		return false
	}
	details := status.Convert(err).Details()
	if len(details) == 0 {
		return true
	}
	switch detail := details[0].(type) {
	case *v.NoSuchDisk:
		return r.kind == "disk" && detail.Disk == id
	case *v.NoSuchMachine:
		return r.kind == "machine" && detail.Machine == id
	case *v.NoSuchNetwork:
		return r.kind == "network" && detail.Network == id
	case *v.NoSuchPoint:
		return r.kind == "point" && detail.Point == id
	default:
		return false
	}
}

func (r *managed) owns(b *Common, o object) bool {
	if o == nil || o.GetId() == "" || b.Key.ValueString() == "" {
		return false
	}
	labels := o.GetLabels()
	return (b.ID.ValueString() == "" || o.GetId() == b.ID.ValueString()) && labels[stackLabel] == r.Stack && labels[keyLabel] == b.Key.ValueString() && labels[creationLabel] == b.Creation.ValueString()
}

func (r *managed) checked(ctx context.Context, b *Common) (object, error) {
	o, err := r.get(ctx, b.ID.ValueString())
	if err != nil {
		return nil, err
	}
	if !r.owns(b, o) {
		return nil, ownership
	}
	return o, nil
}

func (r *managed) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if strings.TrimSpace(req.ID) == "" {
		resp.Diagnostics.AddError("Missing ID", "Use the Virtax resource ID.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, importedKey, []byte("true"))...)
}

func (r *managed) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	data := r.blank()
	resp.Diagnostics.Append(req.State.Get(ctx, data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	b := data.base()
	o, err := r.get(ctx, b.ID.ValueString())
	if r.missing(err, b.ID.ValueString()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read Virtax "+r.kind, safe(err).Error())
		return
	}
	if b.Key.IsNull() { // Pass-through import has only an ID.
		b.Key = types.StringValue(o.GetLabels()[keyLabel])
		b.Creation = types.StringValue(o.GetLabels()[creationLabel])
	}
	if !r.owns(b, o) {
		resp.Diagnostics.AddError("Refusing unmanaged "+r.kind, ownership.Error())
		return
	}
	if err = observe(data, o); err != nil {
		resp.Diagnostics.AddError("Cannot represent Virtax "+r.kind, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
}

func ambiguous(err error) bool {
	switch status.Code(err) {
	case codes.DeadlineExceeded, codes.Unavailable, codes.Unknown, codes.Internal, codes.Canceled, codes.Aborted, codes.DataLoss:
		return true
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func (r *managed) createOnce(ctx context.Context, data model) (object, error) {
	// Serialize preflight and submission in this provider process only.
	r.CreateLock.Lock()
	defer r.CreateLock.Unlock()
	b := data.base()
	matches, err := r.find(ctx, b.Key.ValueString())
	if err != nil {
		return nil, safe(err)
	}
	if len(matches) != 0 {
		return nil, errors.New("resource_key already present in this stack. Inspect matches and use tofu import ADDRESS ID. No create was sent")
	}
	var token [16]byte
	rand.Read(token[:])
	b.Creation = types.StringValue(fmt.Sprintf("%x", token))
	// Reserve part of the overall deadline for a read-only reconciliation.
	deadline, _ := ctx.Deadline()
	attempt, cancel := context.WithDeadline(ctx, deadline.Add(-min(10*time.Second, r.Timeout/4)))
	defer cancel()
	o, err := r.issueCreate(attempt, data)
	if err == nil && r.owns(b, o) {
		return o, nil
	}
	if err != nil && !ambiguous(err) {
		return nil, safe(err)
	}
	matches, listErr := r.find(ctx, b.Key.ValueString())
	if listErr == nil && len(matches) == 1 && r.owns(b, matches[0]) {
		return matches[0], nil
	}
	return nil, fmt.Errorf("outcome unknown for creation_id %s. Inspect stack_id and resource_key in Virtax before retrying. Use tofu import ADDRESS ID for a confirmed match. No create retry was sent", b.Creation.ValueString())
}

func (r *managed) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	data := r.blank()
	resp.Diagnostics.Append(req.Plan.Get(ctx, data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	o, err := r.createOnce(ctx, data)
	if err != nil {
		resp.Diagnostics.AddError("Cannot create Virtax "+r.kind, err.Error())
		return
	}
	b := data.base()
	b.ID = types.StringValue(o.GetId())
	o, err = r.wait(ctx, b, false)
	if err == nil {
		if disk, ok := data.(*diskModel); ok {
			o, err = r.grow(ctx, disk, o.(*v.Disk))
		}
	}
	if err == nil {
		err = observe(data, o)
	}
	if err != nil {
		resp.Diagnostics.AddError("Virtax "+r.kind+" created, completion unconfirmed", fmt.Sprintf("%s. Inspect the object, then use tofu import ADDRESS %s before another apply.", safe(err), b.ID.ValueString()))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
}

func (r *managed) grow(ctx context.Context, x *diskModel, actual *v.Disk) (object, error) {
	if x.Size.IsUnknown() || x.Size.IsNull() {
		return actual, nil
	}
	want := uint64(x.Size.ValueInt64())
	if want < actual.Size {
		return nil, errors.New("disk shrink rejected: size_bytes is below live capacity")
	}
	if want == actual.Size {
		return actual, nil
	}
	_, err := r.Disk.Grow(ctx, &d.GrowRequest{Disk: actual.Id, Size: want})
	if err != nil {
		return nil, err
	}
	return r.wait(ctx, &x.Common, false)
}

func (r *managed) applyUpdate(ctx context.Context, data model, old model) (object, error) {
	b := data.base()
	prior := old.base()
	b.ID = prior.ID
	b.Creation = prior.Creation
	if !b.Key.Equal(prior.Key) {
		return nil, ownership
	}
	o, err := r.checked(ctx, prior)
	if err != nil {
		return nil, err
	}
	switch x := data.(type) {
	case *diskModel:
		o, err = r.grow(ctx, x, o.(*v.Disk))
	case *machineModel:
		vm := o.(*c.Placed)
		resize := &m.ResizeRequest{Machine: vm.Id}
		if x.Point.IsNull() {
			if n := x.CPUs.ValueInt64(); n > 0 && n != int64(vm.Shape.GetCpus()) {
				resize.Cpus = proto.Uint32(uint32(n))
			}
			if n := x.Memory.ValueInt64(); n > 0 && n != int64(vm.Shape.GetMemory()) {
				resize.Memory = proto.Uint64(uint64(n))
			}
		}
		if resize.Cpus != nil || resize.Memory != nil {
			o, err = r.Machine.Resize(ctx, resize)
		}
	}
	if err != nil {
		return nil, err
	}
	if !r.owns(prior, o) {
		return nil, ownership
	}
	if b.Name.ValueString() != o.GetName() || !maps.Equal(r.description(b).Labels.Labels, o.GetLabels()) {
		if err = r.rename(ctx, b); err != nil {
			return nil, err
		}
	}
	return r.checked(ctx, b)
}

func (r *managed) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	data, old := r.blank(), r.blank()
	resp.Diagnostics.Append(req.Plan.Get(ctx, data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	o, err := r.applyUpdate(ctx, data, old)
	if err == nil {
		err = observe(data, o)
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot update Virtax "+r.kind, safe(err).Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
}

func (r *managed) destroy(ctx context.Context, b *Common) error {
	o, err := r.checked(ctx, b)
	if r.missing(err, b.ID.ValueString()) {
		return nil
	}
	if err != nil {
		return err
	}
	if vm, ok := o.(*c.Placed); ok && (vm.Phase != v.Phase_PHASE_STOPPED || vm.Wanted != v.Phase_PHASE_STOPPED) {
		if vm.Wanted != v.Phase_PHASE_STOPPED {
			_, err = r.Machine.Stop(ctx, &m.StopRequest{Machine: vm.Id, Force: proto.Bool(false)})
			if err != nil {
				return err
			}
		}
		if _, err = r.wait(ctx, b, true); err != nil {
			return err
		}
	}
	// Never follow links to disks, machines, or networks for deletion.
	err = r.remove(ctx, b.ID.ValueString())
	if r.missing(err, b.ID.ValueString()) {
		return nil
	}
	return err
}

func (r *managed) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	data := r.blank()
	resp.Diagnostics.Append(req.State.Get(ctx, data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	if err := r.destroy(ctx, data.base()); err != nil {
		resp.Diagnostics.AddError("Cannot delete Virtax "+r.kind, safe(err).Error())
	}
}
