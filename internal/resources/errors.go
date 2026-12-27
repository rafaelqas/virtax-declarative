package resources

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	c "virtax-declarative/internal/proto/cluster"
	v "virtax-declarative/internal/proto/machine"
)

var ownership = errors.New("ownership mismatch: check the ID and stack_id, resource_key and creation_id labels before continuing")

// The official clients wait this long for a leader (client/src/wait.rs).
const leaderWait = 10 * time.Second

// detail is the typed reason Virtax attaches to every refusal it makes itself.
func detail(err error) any {
	if details := status.Convert(err).Details(); len(details) > 0 {
		return details[0]
	}
	return nil
}

var plainID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// clean lets a well-formed ID into a diagnostic and nothing else.
func clean(id string) string {
	if plainID.MatchString(id) {
		return id
	}
	return "(unprintable ID)"
}

// explain turns the typed refusals a user can act on into advice.
// It only uses enums, sizes and IDs, never the text a server or image wrote.
func explain(err error) string {
	switch x := detail(err).(type) {
	case *v.NoRoom:
		return "no worker has room for this machine. Lower cpus or memory_bytes, or free capacity in the cluster"
	case *c.PoolFull:
		return "the storage pool is full. Free or add capacity before retrying"
	case *v.NotAStep:
		hint := "a running machine's memory changes in steps of 128 MiB (134217728 bytes). Nearest accepted memory_bytes: " + fmt.Sprint(x.Below)
		if x.Above != nil {
			hint += fmt.Sprint(" or ", *x.Above)
		}
		return hint
	case *v.OverMost:
		return fmt.Sprintf("the request exceeds what this machine can grow to: max_cpus %d, max_memory_bytes %d. Maximums are fixed at creation", x.Most.GetCpus(), x.Most.GetMemory())
	case *v.OverLimit:
		return "a name or label is too long, or there are too many labels. Limits: name 128, label key 63, label value 255, 64 labels"
	case *v.RangeTaken:
		return "range overlaps another network or an address in use. Choose another range"
	case *v.AddressTaken, *c.NoAddressFree:
		return "no usable address is free on this network"
	case *v.Mismatch:
		return "the fork's devices do not match the captured machine. Give the fork a network_id exactly when its source has one, and a boot disk copied from the Point"
	case *v.NothingToRun:
		return "the boot disk's image names no command to run. Use an image with an entrypoint or command"
	case *v.OtherArchitecture:
		return "the boot disk is of another CPU architecture than the machine"
	case *v.NotSmaller:
		return "a disk can grow but never shrink"
	case *v.DiskInUse:
		return "disk " + clean(x.Disk) + " is still attached to machine " + clean(x.Machine)
	case *v.DiskHeld:
		return "disk " + clean(x.Disk) + " still belongs to Point " + clean(x.Point) + ". Remove the Point instead"
	case *v.DiskFrozen:
		return "disk " + clean(x.Disk) + " is frozen in a Point. Copy it with copy_from before use"
	case *v.DiskNotLetGo:
		return "a worker has not released disk " + clean(x.Disk) + " yet. Retry in a moment"
	case *v.DiskNotWhole:
		return "disk " + clean(x.Disk) + " has writes that were never completed. Inspect it with vx before using it"
	case *v.NotReady:
		return "a referenced disk or Point is still being made. Retry when it is ready"
	case *v.NeverReady, *v.PointFailed:
		return "a referenced disk or Point failed and can never become ready. Replace it"
	case *v.NetworkInUse:
		return "machines are still attached to network " + clean(x.Network)
	case *v.WrongPhase:
		return "the machine is in " + x.Phase.String() + ", which does not allow this. Wait for it to settle or inspect it with vx"
	case *v.NoSuchDisk:
		return "disk " + clean(x.Disk) + " does not exist"
	case *v.NoSuchMachine:
		return "machine " + clean(x.Machine) + " does not exist"
	case *v.NoSuchNetwork:
		return "network " + clean(x.Network) + " does not exist"
	case *v.NoSuchPoint:
		return "Point " + clean(x.Point) + " does not exist"
	case *c.NoLeader:
		return "the control plane has no leader right now. Nothing was changed. Retry when the cluster is healthy"
	case *c.OutcomeUnknown:
		return "the control plane cannot say whether the change was made. Refresh before retrying"
	}
	return ""
}

// safe never passes server-controlled strings or raw transport errors to diagnostics.
func safe(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errors.New("operation timed out or was canceled, refresh state before retrying")
	}
	if s, ok := status.FromError(err); ok {
		hint := explain(err)
		if hint == "" {
			hint = "inspect the object and refresh state before retrying"
			switch s.Code() {
			case codes.PermissionDenied, codes.Unauthenticated:
				hint = "check VIRTAX_API_KEY and cluster permissions"
			case codes.Unavailable, codes.DeadlineExceeded:
				hint = "check VIRTAX_API, TLS and timeout, then refresh"
			case codes.FailedPrecondition:
				hint = "check dependencies, machine phase and resource limits"
			case codes.InvalidArgument:
				hint = "check names, sizes, source and references"
			case codes.ResourceExhausted:
				hint = "the cluster is out of capacity or the request is too large"
			case codes.NotFound:
				hint = "the answer does not name this object, so it is not proof that the object is gone. State was kept. Check VIRTAX_API and any proxy in between"
			}
		}
		return fmt.Errorf("Virtax RPC %s: %s", s.Code(), hint)
	}
	return err
}

// missing is true only when Virtax itself says that this very object is gone.
// A bare NotFound may come from a proxy, and a dependency may be the missing one.
func (r *managed) missing(err error, id string) bool {
	if status.Code(err) != codes.NotFound {
		return false
	}
	switch x := detail(err).(type) {
	case *v.NoSuchDisk:
		return r.kind == "disk" && x.Disk == id
	case *v.NoSuchMachine:
		return r.kind == "machine" && x.Machine == id
	case *v.NoSuchNetwork:
		return r.kind == "network" && x.Network == id
	case *v.NoSuchPoint:
		return r.kind == "point" && x.Point == id
	}
	return false
}

// ambiguous means that a write may or may not have been made.
func ambiguous(err error) bool {
	if notMade(err) {
		return false
	}
	switch status.Code(err) {
	case codes.DeadlineExceeded, codes.Unavailable, codes.Unknown, codes.Internal, codes.Canceled, codes.Aborted, codes.DataLoss:
		return true
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// notMade lists the only refusals after which the same write may be sent again:
// Virtax states by type that nothing was proposed (failure.rs: no_leader), or
// that the same call goes through a moment later (apply.rs: not_let_go).
func notMade(err error) bool {
	switch detail(err).(type) {
	case *c.NoLeader, *v.DiskNotLetGo:
		return true
	}
	return false
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// again repeats op while it fails in a way that accepts says is safe to repeat.
// It keeps the last answer, which says more than an expired deadline.
func again(ctx context.Context, most time.Duration, accepts func(error) bool, op func() error) error {
	end := time.Now().Add(most)
	for delay := 200 * time.Millisecond; ; delay = min(2*delay, time.Second) {
		err := op()
		if err == nil || !accepts(err) || ctx.Err() != nil || time.Now().Add(delay).After(end) || pause(ctx, delay) != nil {
			return err
		}
	}
}

func unavailable(err error) bool { return status.Code(err) == codes.Unavailable }

// read repeats a call that changes nothing.
func read(ctx context.Context, op func() error) error {
	return again(ctx, leaderWait, unavailable, op)
}

// write repeats a change only after a typed statement that it was not made.
func write(ctx context.Context, op func() error) error {
	return again(ctx, leaderWait, notMade, op)
}
