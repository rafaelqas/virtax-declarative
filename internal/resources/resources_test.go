package resources

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"virtax-declarative/internal/client"
	d "virtax-declarative/internal/proto/control/disk"
	n "virtax-declarative/internal/proto/control/network"
	v "virtax-declarative/internal/proto/machine"
)

type netStub struct {
	n.NetworkClient
	mode    string
	obj     *v.Network
	calls   int
	removed bool
	err     error
}

func (s *netStub) Create(ctx context.Context, r *n.CreateRequest, _ ...grpc.CallOption) (*v.Network, error) {
	s.calls++
	s.obj = &v.Network{Id: "new", Name: r.Described.GetName(), Labels: maps.Clone(r.Described.Labels.Labels)}
	switch s.mode {
	case "timeout":
		<-ctx.Done()
		return nil, ctx.Err()
	case "rejected":
		return nil, status.Error(codes.PermissionDenied, "sensitive detail")
	case "wrong":
		s.obj.Labels[creationLabel] = "other"
	case "missing":
		s.obj = nil
	}
	return nil, status.Error(codes.Unavailable, "sensitive detail")
}

func (s *netStub) List(_ context.Context, r *n.ListRequest, _ ...grpc.CallOption) (*n.ListAnswer, error) {
	a := &n.ListAnswer{}
	if s.obj != nil {
		a.Networks = append(a.Networks, s.obj)
		if s.mode == "duplicate" {
			a.Networks = append(a.Networks, s.obj)
		}
	}
	return a, nil
}

func (s *netStub) Get(context.Context, *n.GetRequest, ...grpc.CallOption) (*v.Network, error) {
	return s.obj, s.err
}

func (s *netStub) Remove(context.Context, *n.RemoveRequest, ...grpc.CallOption) (*n.RemoveAnswer, error) {
	s.removed = true
	return &n.RemoveAnswer{}, nil
}

func fixture(s *netStub) *managed {
	r := Network().(*managed)
	r.Client = &client.Client{Stack: "owner", Network: s, Timeout: 100 * time.Millisecond}
	return r
}

func networkData() *networkModel {
	return &networkModel{Common: Common{Name: types.StringValue("test"), Key: types.StringValue("private"), Labels: stringMap(nil)}}
}

func TestAmbiguousCreate(t *testing.T) {
	for _, mode := range []string{"lost", "timeout", "duplicate", "wrong", "missing", "rejected", "preexisting"} {
		t.Run(mode, func(t *testing.T) {
			s := &netStub{mode: mode}
			r := fixture(s)
			ctx, cancel := context.WithTimeout(t.Context(), r.Timeout)
			defer cancel()
			if mode == "preexisting" {
				s.obj = &v.Network{Id: "old"}
			}
			got, err := r.createOnce(ctx, networkData())
			if mode == "lost" || mode == "timeout" {
				if err != nil || got.GetId() != "new" {
					t.Fatalf("reconciliation failed: %v", err)
				}
			} else if err == nil || strings.Contains(err.Error(), "sensitive detail") || mode != "rejected" && !strings.Contains(err.Error(), "tofu import") {
				t.Fatalf("unsafe recovery: %v", err)
			}
			if mode == "preexisting" && s.calls != 0 || mode != "preexisting" && s.calls != 1 {
				t.Fatalf("creates: %d", s.calls)
			}
		})
	}
}

func TestReadAndOwnership(t *testing.T) {
	ctx := t.Context()
	data := networkData()
	data.ID = types.StringValue("net")
	data.Creation = types.StringValue("nonce")
	s := &netStub{}
	r := fixture(s)
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	state := tfsdk.State{Schema: schema.Schema}
	if diags := state.Set(ctx, data); diags.HasError() {
		t.Fatal(diags)
	}
	// Only a typed answer about this very object proves that it is gone (F-14).
	gone, _ := status.New(codes.NotFound, "sensitive detail").WithDetails(&v.NoSuchNetwork{Network: "net"})
	s.err = gone.Err()
	resp := resource.ReadResponse{State: state}
	if r.Read(ctx, resource.ReadRequest{State: state}, &resp); !resp.State.Raw.IsNull() || resp.Diagnostics.HasError() {
		t.Fatal("missing object retained")
	}
	for _, code := range []codes.Code{codes.Unauthenticated, codes.PermissionDenied, codes.Unavailable, codes.DeadlineExceeded, codes.NotFound} {
		s.err = status.Error(code, "sensitive detail")
		resp := resource.ReadResponse{State: state}
		r.Read(ctx, resource.ReadRequest{State: state}, &resp)
		if !resp.State.Raw.Equal(state.Raw) || !resp.Diagnostics.HasError() || strings.Contains(resp.Diagnostics[0].Detail(), "sensitive detail") {
			t.Fatalf("unsafe handling of %v", code)
		}
	}
	st, _ := status.New(codes.NotFound, "").WithDetails(&v.NoSuchDisk{Disk: "other"})
	if r.missing(st.Err(), "net") {
		t.Fatal("dependency evicted state")
	}
	s.err = nil
	for _, key := range []string{stackLabel, keyLabel, creationLabel} {
		s.obj = &v.Network{Id: "net", Labels: r.description(&data.Common).Labels.Labels}
		s.obj.Labels[key] = "wrong"
		if err := r.destroy(ctx, &data.Common); !errors.Is(err, ownership) || s.removed {
			t.Fatalf("unsafe delete on %s", key)
		}
	}
}

func TestValidation(t *testing.T) {
	for _, bad := range []model{
		&networkModel{Range: types.StringValue("10.0.0.1/24")},
		&diskModel{Image: types.StringValue("oci"), Copy: types.StringValue("disk")},
		&diskModel{Empty: types.BoolValue(true)},
		&diskModel{Size: types.Int64Value(-1)},
		&machineModel{Point: types.StringValue("pt"), CPUs: types.Int64Value(2)},
		&machineModel{CPUs: types.Int64Value(8), MaxCPUs: types.Int64Value(4)},
		&pointModel{Common: Common{Labels: stringMap(map[string]string{creationLabel: "forged"})}},
	} {
		var diagnostics diag.Diagnostics
		validate(bad, &diagnostics)
		if !diagnostics.HasError() {
			t.Errorf("accepted %#v", bad)
		}
	}
}

func TestPointAndMachine(t *testing.T) {
	data := &pointModel{}
	err := observe(data, &v.Point{Of: "source", Ready: true, Disks: []*v.PointDisk{{Disk: "frozen", Name: "boot"}}})
	if err != nil || !data.Disks.Equal(stringMap(map[string]string{"boot": "frozen"})) || data.Machine.ValueString() != "source" {
		t.Fatal("incorrect Point read")
	}
	x := &machineModel{Point: types.StringValue("point"), Disk: types.StringValue("copy"), Network: types.StringValue("private")}
	req := machineRequest(x, nil)
	if req.Start.GetPoint().GetDisk() != "copy" || req.Start.GetOci() != nil || req.Devices[0].GetNet().Egress.GetEverything() {
		t.Fatal("unsafe fork")
	}
	x.Point = types.StringNull()
	normal := machineRequest(x, nil)
	if normal.Start.GetOci().Size.Cpus != 1 || normal.Start.GetOci().Size.Memory != 1<<30 {
		t.Fatal("wrong OCI defaults")
	}
}

type waitingDisk struct {
	d.DiskClient
	obj *v.Disk
}

func (w waitingDisk) Get(context.Context, *d.GetRequest, ...grpc.CallOption) (*v.Disk, error) {
	return w.obj, nil
}

func TestDiskImportAndWait(t *testing.T) {
	r := Disk().(*managed)
	disk := &v.Disk{Id: "d", Size: 500, Labels: map[string]string{stackLabel: "owner", keyLabel: "test"}, Says: &v.ImageSays{Image: "copied-ancestor"}}
	r.Client = &client.Client{Stack: "owner", Disk: waitingDisk{obj: disk}}
	data := &diskModel{}
	if err := observe(data, disk); err != nil || data.sources() != 0 {
		t.Fatal("invented provenance")
	}
	data.Size = types.Int64Value(100)
	if _, err := r.grow(t.Context(), data, disk); err == nil {
		t.Fatal("accepted shrink")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.wait(ctx, &data.Common, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unbounded wait: %v", err)
	}
	disk.Doubtful = proto.String("sensitive detail")
	if _, err := r.wait(t.Context(), &data.Common, false); err == nil || strings.Contains(err.Error(), "sensitive detail") {
		t.Fatal("unsafe failure")
	}
}
