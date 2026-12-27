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
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"google.golang.org/protobuf/proto"

	c "virtax-declarative/internal/proto/cluster"
	d "virtax-declarative/internal/proto/control/disk"
	m "virtax-declarative/internal/proto/control/machine"
	v "virtax-declarative/internal/proto/machine"
)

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
	var o object
	get := func() (err error) { o, err = r.get(ctx, b.ID.ValueString()); return err }
	err := read(ctx, get)
	if r.missing(err, b.ID.ValueString()) {
		// A control node answers from its own copy, which may trail the leader
		// for a moment. Forget an object only when it is still gone later.
		pause(ctx, min(time.Second, r.Timeout/4))
		if err = read(ctx, get); r.missing(err, b.ID.ValueString()) {
			resp.State.RemoveResource(ctx)
			return
		}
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
	if note := health(o); note != "" {
		resp.Diagnostics.AddWarning("Virtax "+r.kind+" "+b.ID.ValueString()+" needs attention", note)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
}

// health reports what the plan cannot show as a change.
func health(o object) string {
	switch x := o.(type) {
	case *c.Placed:
		if x.Phase != v.Phase_PHASE_RUNNING {
			return "The machine is in " + x.Phase.String() + ", not running. This provider does not manage power, so the plan shows no change for it. Start it with vx machine start, or replace it."
		}
	case *v.Disk:
		if x.Failed != nil || x.Doubtful != nil {
			return "Virtax reports that this disk failed or cannot be vouched for. Inspect it with vx disk get before relying on it."
		}
	case *v.Point:
		if x.Failed != nil || x.Doubtful != nil {
			return "Virtax reports that this Point failed or cannot be vouched for. Inspect it with vx point get before forking from it."
		}
	}
	return ""
}

func (r *managed) createOnce(ctx context.Context, data model) (object, error) {
	b := data.base()
	// Serialize preflight and submission of one key in this provider process.
	// Other keys are not held up by a slow call.
	defer r.Lock(r.kind + "/" + b.Key.ValueString())()
	var matches []object
	err := read(ctx, func() (err error) { matches, err = r.find(ctx, b.Key.ValueString()); return err })
	if err != nil {
		return nil, safe(err)
	}
	if len(matches) != 0 {
		ids := make([]string, len(matches))
		for i, o := range matches {
			ids[i] = clean(o.GetId())
		}
		return nil, fmt.Errorf("resource_key already present in this stack: %s. No create was sent. If this is what an earlier apply left behind, inspect it and use tofu import ADDRESS ID (or terraform import). If this replaces it with create_before_destroy, give the new object its own resource_key", strings.Join(ids, ", "))
	}
	var token [16]byte
	rand.Read(token[:])
	b.Creation = types.StringValue(fmt.Sprintf("%x", token))
	// Reserve part of the overall deadline for a read-only reconciliation.
	reserve := min(10*time.Second, r.Timeout/4)
	deadline, _ := ctx.Deadline()
	attempt, cancel := context.WithDeadline(ctx, deadline.Add(-reserve))
	defer cancel()
	var o object
	err = write(attempt, func() (err error) { o, err = r.issueCreate(attempt, data); return err })
	if err == nil && r.owns(b, o) {
		return o, nil
	}
	if err != nil && !ambiguous(err) {
		return nil, safe(err)
	}
	if o = r.reconcile(ctx, b, reserve); o != nil {
		return o, nil
	}
	return nil, fmt.Errorf("outcome unknown for creation_id %s. The object may still appear. Inspect stack_id and resource_key in Virtax before retrying. Use tofu import ADDRESS ID (or terraform import) for a confirmed match. No create retry was sent", b.Creation.ValueString())
}

// reconcile looks for the object of an attempt whose answer was lost. A change
// can be agreed after its answer was given up, so one empty List proves nothing.
// It also runs after an interrupt, for the reserved time only.
func (r *managed) reconcile(ctx context.Context, b *Common, reserve time.Duration) object {
	window := reserve
	if deadline, ok := ctx.Deadline(); ok && ctx.Err() == nil {
		window = max(reserve, min(30*time.Second, time.Until(deadline)))
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), window)
	defer cancel()
	for delay := 200 * time.Millisecond; ; delay = min(2*delay, 2*time.Second) {
		matches, err := r.find(ctx, b.Key.ValueString())
		if err == nil && len(matches) == 1 && r.owns(b, matches[0]) {
			return matches[0]
		}
		if err == nil && len(matches) != 0 || pause(ctx, delay) != nil {
			return nil
		}
	}
}

func (r *managed) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	data := r.blank()
	resp.Diagnostics.Append(req.Plan.Get(ctx, data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Values that were unknown while planning are known now. Check them again
	// before anything is sent.
	if validate(data, &resp.Diagnostics); resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	o, err := r.createOnce(ctx, data)
	if err != nil {
		resp.Diagnostics.AddError("Cannot create Virtax "+r.kind, err.Error())
		return
	}
	// The object exists from here on. Every way out records it, so that the
	// CLI keeps it as tainted when something below fails.
	b := data.base()
	b.ID = types.StringValue(o.GetId())
	latest, err := r.wait(ctx, b, false)
	if disk, ok := data.(*diskModel); ok && err == nil {
		latest, err = r.grow(ctx, disk, latest.(*v.Disk))
	}
	if latest != nil {
		o = latest
	}
	if seen := observe(data, o); err == nil {
		err = seen
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
	if err == nil {
		return
	}
	known, e := tftypes.Transform(resp.State.Raw, func(_ *tftypes.AttributePath, x tftypes.Value) (tftypes.Value, error) {
		if !x.IsKnown() {
			return tftypes.NewValue(x.Type(), nil), nil
		}
		return x, nil
	})
	if e == nil {
		resp.State.Raw = known
	}
	resp.Diagnostics.AddError("Virtax "+r.kind+" created, completion unconfirmed", fmt.Sprintf("%s. %s %s exists and stays in state as tainted: the next apply replaces it and destroy removes it. If it turns out healthy, keep it with tofu untaint ADDRESS (or terraform untaint).", safe(err), r.kind, clean(b.ID.ValueString())))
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
	err := write(ctx, func() error {
		_, err := r.Disk.Grow(ctx, &d.GrowRequest{Disk: actual.Id, Size: want})
		return err
	})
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
	var o object
	fetch := func() (err error) { o, err = r.checked(ctx, prior); return err }
	if err := read(ctx, fetch); err != nil {
		return nil, err
	}
	var err error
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
				if hint := misstep(int64(vm.Shape.GetMemory()), n); hint != "" {
					return nil, errors.New(hint)
				}
				resize.Memory = proto.Uint64(uint64(n))
			}
		}
		if resize.Cpus != nil || resize.Memory != nil {
			err = write(ctx, func() (err error) { o, err = r.Machine.Resize(ctx, resize); return err })
		}
	}
	if err != nil {
		return nil, err
	}
	if !r.owns(prior, o) {
		return nil, ownership
	}
	if b.Name.ValueString() != o.GetName() || !maps.Equal(r.description(b).Labels.Labels, o.GetLabels()) {
		if err = write(ctx, func() error { return r.rename(ctx, b) }); err != nil {
			return nil, err
		}
	}
	err = read(ctx, fetch)
	return o, err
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
	id := b.ID.ValueString()
	var o object
	fetch := func() (err error) { o, err = r.checked(ctx, b); return err }
	err := read(ctx, fetch)
	if r.missing(err, id) {
		return nil
	}
	if err != nil {
		return err
	}
	// A hibernated machine can be removed as it is.
	if vm, ok := o.(*c.Placed); ok && vm.Wanted != v.Phase_PHASE_HIBERNATED && (vm.Phase != v.Phase_PHASE_STOPPED || vm.Wanted != v.Phase_PHASE_STOPPED) {
		if vm.Wanted != v.Phase_PHASE_STOPPED {
			err = write(ctx, func() error {
				_, err := r.Machine.Stop(ctx, &m.StopRequest{Machine: vm.Id, Force: proto.Bool(false)})
				return err
			})
			if err != nil {
				return err
			}
		}
		// A live worker confirms the stop. A dead one never does, and then
		// Virtax itself allows Remove (apply.rs: worker_gone). It also refuses
		// Remove while the machine may still run, so asking is always safe.
		grace, cancel := context.WithTimeout(ctx, min(30*time.Second, r.Timeout/2))
		_, err = r.wait(grace, b, true)
		cancel()
		if errors.Is(err, ownership) {
			return err
		}
	}
	// Never follow links to disks, machines, or networks for deletion.
	// IDs are never reused, so repeating Remove cannot reach another object.
	// Ownership is read again before each attempt.
	return again(ctx, r.Timeout, func(err error) bool {
		_, moving := detail(err).(*v.WrongPhase)
		return moving || notMade(err) || ambiguous(err)
	}, func() error {
		err := read(ctx, fetch)
		if err == nil {
			err = r.remove(ctx, id)
		}
		if r.missing(err, id) {
			return nil
		}
		return err
	})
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
