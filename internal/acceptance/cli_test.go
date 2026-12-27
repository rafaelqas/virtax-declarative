package acceptance

import (
	"os"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	"virtax-declarative/internal/double"
	v "virtax-declarative/internal/proto/machine"
)

func TestCLI(t *testing.T) {
	f := setup(t, double.Faults{ReadyAfter: 1})
	f.Disks["outside"] = &v.Disk{Id: "outside", Ready: true}
	config, err := os.ReadFile("../../examples/fork/main.tf")
	must(t, err)
	write := f.raw
	write(string(config))
	run := func(want int, args ...string) string {
		t.Helper()
		code, out := f.run(args...)
		if code != want {
			t.Fatalf("%v: exit %d, expected %d\n%s", args, code, want, out)
		}
		return out
	}
	run(0, "init")
	run(0, "validate")
	run(0, "providers", "schema", "-json")
	plan := func(code int) { run(code, "plan", "-detailed-exitcode") }
	apply := func() { run(0, "apply", "-auto-approve") }
	plan(2)
	if f.writes() != 0 {
		t.Fatal("initial plan mutated fixture")
	}
	apply()
	initial := f.writes()
	plan(0)
	apply()
	if f.writes() != initial || initial != 7 {
		t.Fatalf("expected 7 writes, got %d", f.writes())
	}
	var networkID, pointID, sourceID, scratchID string
	f.Lock()
	for id, o := range f.Networks {
		networkID = id
		o.Name = "drift"
	}
	for id, o := range f.Points {
		pointID = id
		sourceID = o.Of
	}
	for id, o := range f.Disks {
		if o.Name == "scratch" {
			scratchID = id
		}
	}
	f.Unlock()
	plan(2)
	if f.writes() != initial {
		t.Fatal("refresh mutated fixture")
	}
	apply()
	plan(0)
	f.Lock()
	f.Faults.Deny = codes.PermissionDenied
	f.Unlock()
	plan(1)
	f.Lock()
	f.Faults.Deny = codes.OK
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
	resized := f.Machines[sourceID].Shape.Cpus
	f.Unlock()
	if resized != 2 {
		t.Fatal("resize did not reach machine")
	}
	f.Lock()
	captures := strings.Count(strings.Join(f.Writes, ","), "/Capture")
	f.Unlock()
	if captures != 1 {
		t.Fatal("silent recapture")
	}
	// The Point was imported above. A revision cannot be told apart from one that
	// was in the configuration all along, so it must not replace the Point.
	before := f.writes()
	if !strings.Contains(run(1, "apply", "-auto-approve", "-var=revision=next"), "Refusing to replace an imported point") || f.writes() != before {
		t.Fatal("import led to a replacement")
	}
	// Destroying it on purpose is the explicit way out. A Point captured by the
	// provider is then replaced by a new revision as documented.
	run(0, "destroy", "-auto-approve", "-target=virtax_point.warm")
	run(0, "apply", "-auto-approve", "-var=revision=next")
	pointID = f.ids()["redis-warm"]
	run(0, "apply", "-auto-approve", "-var=revision=last")
	run(0, "plan", "-detailed-exitcode", "-var=revision=last")
	f.Lock()
	_, oldPoint := f.Points[pointID]
	captures = strings.Count(strings.Join(f.Writes, ","), "/Capture")
	f.Unlock()
	if oldPoint || captures != 3 {
		t.Fatal("expected one explicit replacement")
	}
	run(0, "destroy", "-auto-approve", "-var=revision=last")
	f.Lock()
	defer f.Unlock()
	if len(f.Disks) != 1 || f.Disks["outside"] == nil || len(f.Networks)+len(f.Machines)+len(f.Points) != 0 {
		t.Fatalf("unexpected residual objects: %v", f.Writes)
	}
}
