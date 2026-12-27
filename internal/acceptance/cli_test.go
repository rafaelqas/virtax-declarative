package acceptance

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	c "virtax-declarative/internal/proto/cluster"
	d "virtax-declarative/internal/proto/control/disk"
	m "virtax-declarative/internal/proto/control/machine"
	n "virtax-declarative/internal/proto/control/network"
	p "virtax-declarative/internal/proto/control/point"
	v "virtax-declarative/internal/proto/machine"
)

func TestCLI(t *testing.T) {
	cli := os.Getenv("VIRTAX_TEST_CLI")
	if cli == "" {
		t.Skip("set VIRTAX_TEST_CLI=tofu or terraform to run the local gRPC double")
	}
	if cli != "tofu" && cli != "terraform" {
		t.Fatal("unknown CLI")
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:7400")
	must(t, e)
	f := &fake{networks: map[string]*v.Network{}, machines: map[string]*c.Placed{}, points: map[string]*v.Point{}, disks: map[string]*v.Disk{"outside": {Id: "outside", Ready: true}}}
	server := grpc.NewServer(grpc.UnaryInterceptor(f.intercept))
	n.RegisterNetworkServer(server, networks{fake: f})
	d.RegisterDiskServer(server, disks{fake: f})
	m.RegisterMachineServer(server, machines{fake: f})
	p.RegisterPointServer(server, points{fake: f})
	go server.Serve(listener)
	defer server.Stop()
	work := t.TempDir()
	mirror := filepath.Join(work, "mirror")
	out := filepath.Join(mirror, "registry.terraform.io", "virtax-declarative", "virtax", "0.1.0", runtime.GOOS+"_"+runtime.GOARCH, "terraform-provider-virtax_v0.1.0")
	if runtime.GOOS == "windows" {
		out += ".exe"
	}
	build := exec.Command("go", "build", "-o", out, "../..")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	rc := filepath.Join(work, "local.rc")
	must(t, os.WriteFile(rc, []byte(fmt.Sprintf("provider_installation {\n filesystem_mirror {\n path = %q\n }\n}\n", filepath.ToSlash(mirror))), 0600))
	config, err := os.ReadFile("../../examples/fork/main.tf")
	must(t, err)
	write := func(s string) { must(t, os.WriteFile(filepath.Join(work, "main.tf"), []byte(s), 0600)) }
	write(string(config))
	run := func(want int, args ...string) string {
		t.Helper()
		start := time.Now()
		cmd := exec.Command(cli, args...)
		cmd.Dir = work
		for _, kv := range os.Environ() {
			upper := strings.ToUpper(kv)
			if !strings.HasPrefix(upper, "TF_") && !strings.HasPrefix(upper, "TOFU_") && !strings.HasPrefix(upper, "VIRTAX_") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, "VIRTAX_API=127.0.0.1", "TF_CLI_CONFIG_FILE="+rc, "TF_VAR_stack_id=local-fixture", "TF_INPUT=0", "TF_CLI_ARGS=-no-color", "CHECKPOINT_DISABLE=1")
		b, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || strings.Contains(string(b), "private-server-detail") {
			t.Fatalf("%v: %v, expected %d\n%s", args, err, want, b)
		}
		t.Logf("%s %s → %d (%s)", cli, strings.Join(args, " "), want, time.Since(start).Round(time.Millisecond))
		return string(b)
	}
	run(0, "init")
	run(0, "validate")
	run(0, "providers", "schema", "-json")
	plan := func(code int) { run(code, "plan", "-detailed-exitcode") }
	apply := func() { run(0, "apply", "-auto-approve") }
	plan(2)
	if f.count() != 0 {
		t.Fatal("initial plan mutated fixture")
	}
	apply()
	initial := f.count()
	plan(0)
	apply()
	if f.count() != initial || initial != 7 {
		t.Fatalf("expected 7 writes, got %d", f.count())
	}
	var networkID, pointID, sourceID, scratchID string
	f.Lock()
	for id, o := range f.networks {
		networkID = id
		o.Name = "drift"
	}
	for id, o := range f.points {
		pointID = id
		sourceID = o.Of
	}
	for id, o := range f.disks {
		if o.Name == "scratch" {
			scratchID = id
		}
	}
	f.Unlock()
	plan(2)
	if f.count() != initial {
		t.Fatal("refresh mutated fixture")
	}
	apply()
	plan(0)
	f.Lock()
	f.fail = codes.PermissionDenied
	f.Unlock()
	plan(1)
	f.Lock()
	f.fail = codes.OK
	f.Unlock()
	plan(0)
	for _, pair := range [][2]string{{"virtax_network.private", networkID}, {"virtax_machine.source", sourceID}, {"virtax_point.warm", pointID}, {"virtax_disk.scratch", scratchID}} {
		if pair[0] == "virtax_disk.scratch" {
			write(strings.Replace(string(config), "  empty        = true", "", 1))
			if !strings.Contains(run(1, "plan"), "Disk origin removed") {
				t.Fatal("unsafe source removal")
			}
		}
		run(0, "state", "rm", pair[0])
		run(0, "import", pair[0], pair[1])
		plan(0)
	}
	run(0, "apply", "-auto-approve", "-var=extra_bytes=2147483648")
	if !strings.Contains(run(1, "plan"), "Disk shrink rejected") {
		t.Fatal("missing shrink rejection")
	}
	changed := strings.Replace(string(config), "  empty        = true", "", 1)
	changed = strings.Replace(changed, "default = 1073741824", "default = 2147483648", 1)
	changed = strings.Replace(changed, "cpus         = 1", "cpus         = 2", 1)
	write(changed)
	apply()
	plan(0)
	f.Lock()
	resized := f.machines[sourceID].Shape.Cpus
	f.Unlock()
	if resized != 2 {
		t.Fatal("resize did not reach machine")
	}
	f.Lock()
	captures := strings.Count(strings.Join(f.writes, ","), "/Capture")
	f.Unlock()
	if captures != 1 {
		t.Fatal("silent recapture")
	}
	run(0, "apply", "-auto-approve", "-var=revision=next")
	run(0, "plan", "-detailed-exitcode", "-var=revision=next")
	f.Lock()
	_, oldPoint := f.points[pointID]
	captures = strings.Count(strings.Join(f.writes, ","), "/Capture")
	f.Unlock()
	if oldPoint || captures != 2 {
		t.Fatal("expected one explicit replacement")
	}
	run(0, "destroy", "-auto-approve", "-var=revision=next")
	f.Lock()
	defer f.Unlock()
	if len(f.disks) != 1 || f.disks["outside"] == nil || len(f.networks)+len(f.machines)+len(f.points) != 0 {
		t.Fatalf("unexpected residual objects: %v", f.writes)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
