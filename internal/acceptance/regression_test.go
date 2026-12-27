package acceptance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"virtax-declarative/internal/double"
	v "virtax-declarative/internal/proto/machine"
)

// Each test is named after the audit finding it keeps fixed (audit/AUDIT-REPORT.md).

const image = `
resource "virtax_disk" "boot" {
  resource_key = "boot"
  name         = "boot"
  image        = "registry.example/%s"
}
`

const empty = `
resource "virtax_disk" "data" {
  resource_key = "data"
  name         = "data"
  empty        = true
  size_bytes   = 1073741824
}
`

func vm(extra string) string {
	return fmt.Sprintf(image, "redis") + `
resource "virtax_machine" "vm" {
  resource_key = "vm"
  name         = "vm"
  disk_id      = virtax_disk.boot.id
` + extra + "\n}\n"
}

func point(extra string) string {
	return `
resource "virtax_point" "warm" {
  resource_key = "warm"
  name         = "warm"
  machine_id   = virtax_machine.vm.id
  ` + extra + "\n}\n"
}

// fork takes the provenance arguments apart, which an import has to leave out.
func fork(origin, source string) string {
	return `
resource "virtax_disk" "clone" {
  resource_key = "clone"
  name         = "clone"
  ` + origin + `
}
resource "virtax_machine" "fork" {
  resource_key = "fork"
  name         = "fork"
  disk_id      = virtax_disk.clone.id
  ` + source + "\n}\n"
}

const (
	fromPoint = `copy_from = virtax_point.warm.disks["boot"]`
	ofPoint   = `point_id = virtax_point.warm.id`
)

// F-01: a wrong image tag is accepted by Virtax and fails while it is pulled.
func TestF01_FailedImage(t *testing.T) {
	e := setup(t, double.Faults{FailImages: "typo"})
	e.write("20s", fmt.Sprintf(image, "typo"))
	e.refused([]string{"check its name and tag", "stays in state as tainted"}, "apply", "-auto-approve")
	e.held("virtax_disk.boot", 1)
	e.write("20s", fmt.Sprintf(image, "redis"))
	if e.apply() != 0 {
		t.Error("STUCK: correcting the image does not converge")
	}
	e.converged()
	e.gone(0)
}

func TestF01_TransientErrors(t *testing.T) {
	// One restart of a control node, then a node that trails the leader.
	for name, f := range map[string]double.Faults{"unavailable": {ReadyAfter: 2, FailGets: 4}, "stale": {ReadyAfter: 1, StaleGets: 2}} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, f)
			e.write("20s", empty)
			e.must("apply", "-auto-approve")
			e.held("virtax_disk.data", 1)
			e.converged()
			e.gone(0)
		})
	}
}

// F-01: every kind that settles later stays tracked when time runs out.
func TestF01_Timeout(t *testing.T) {
	e := setup(t, double.Faults{})
	steps := []struct {
		body, address string
		objects       int
	}{
		{fmt.Sprintf(image, "redis"), "virtax_disk.boot", 1},
		{vm(""), "virtax_machine.vm", 2},
		{vm("") + point(""), "virtax_point.warm", 4}, // with its frozen disk
	}
	for _, step := range steps {
		e.set(func(f *double.Faults) { f.ReadyAfter = 1000 })
		e.write("2s", step.body)
		e.refused([]string{"completion unconfirmed", "untaint"}, "apply", "-auto-approve")
		e.held(step.address, step.objects)
		// It was only slow. Keep it instead of making it again.
		e.set(func(f *double.Faults) { f.ReadyAfter = 0 })
		e.must("untaint", step.address)
		e.write("20s", step.body)
		if a := e.actions(); len(a) != 0 {
			t.Errorf("untainted object is not kept: %v", a)
		}
	}
	e.gone(0)
}

// F-01: Ctrl-C while the object is being made, and while its answer is awaited.
func TestF01_Interrupt(t *testing.T) {
	for name, f := range map[string]double.Faults{"settling": {NeverReady: true}, "unanswered": {Hang: "Disk/Create"}} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, f)
			e.write("40s", empty)
			args := []string{"apply", "-auto-approve"}
			cmd := e.command(args...)
			grouped(cmd)
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &out
			must(t, cmd.Start())
			for start := time.Now(); e.Count() == 0; time.Sleep(50 * time.Millisecond) {
				if time.Since(start) > 30*time.Second {
					cmd.Process.Kill()
					t.Fatalf("no object was made: %s", out.String())
				}
			}
			time.Sleep(time.Second)
			start := time.Now()
			must(t, interrupt(cmd))
			cmd.Wait()
			e.report(append(args, "(interrupted)"), cmd.ProcessState.ExitCode(), out.String())
			if !strings.Contains(out.String(), "execution halted") {
				t.Errorf("the CLI did not see the interrupt: %s", out.String())
			}
			if d := time.Since(start); d > 20*time.Second {
				t.Errorf("stopped only after %s", d)
			}
			e.held("virtax_disk.data", 1)
			e.set(func(f *double.Faults) { *f = double.Faults{} })
			e.gone(0)
		})
	}
}

// F-02: Virtax rounds an off-step maximum down. Refuse it before anything exists.
func TestF02_MaximumOffStep(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", vm("  memory_bytes = 1073741824\n  max_memory_bytes = 1600000000"))
	e.still(func() {
		e.refused([]string{"128 MiB", "1476395008 or 1610612736"}, "plan")
		e.refused([]string{"128 MiB"}, "apply", "-auto-approve")
	})
	// The default of 1 GiB counts as the start too.
	e.write("20s", vm("  max_memory_bytes = 1600000000"))
	e.still(func() { e.refused([]string{"1476395008 or 1610612736"}, "plan") })
	// Either suggestion is taken as it is.
	e.write("20s", vm("  max_memory_bytes = 1610612736"))
	e.must("apply", "-auto-approve")
	e.converged()
	e.gone(0)
}

// F-02: a maximum that is unknown while planning is checked before the call.
func TestF02_UnknownMaximum(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", "resource \"terraform_data\" \"most\" {\n input = 1600000000\n}\n"+vm("  max_memory_bytes = terraform_data.most.output"))
	e.refused([]string{"128 MiB"}, "apply", "-auto-approve")
	if e.WriteCount("Machine/Create") != 0 {
		t.Error("an off-step maximum reached the server")
	}
	e.write("20s", vm(""))
	e.gone(0)
}

func TestF02_Resize(t *testing.T) {
	e := setup(t, double.Faults{})
	shape := func(memory int) string {
		return vm(fmt.Sprintf("  cpus = 1\n  max_cpus = 4\n  memory_bytes = %d\n  max_memory_bytes = 2147483648", memory))
	}
	e.write("20s", shape(1<<30))
	e.must("apply", "-auto-approve")
	id := e.ids()["vm"]
	for _, memory := range []int{1<<30 + 128<<20, 2 << 30, 1 << 30} {
		e.write("20s", shape(memory))
		if a := e.actions()["virtax_machine.vm"]; len(a) != 1 || a[0] != "update" {
			t.Errorf("resize to %d plans %v", memory, a)
		}
		e.must("apply", "-auto-approve")
		e.converged()
	}
	e.still(func() {
		// Off step from the machine and from its maximum.
		e.write("20s", shape(1500000000))
		e.refused([]string{"128 MiB"}, "apply", "-auto-approve")
		// Without a maximum in the configuration only the machine tells.
		e.write("20s", vm("  memory_bytes = 1000000000"))
		e.refused([]string{"128 MiB", "939524096 or 1073741824"}, "apply", "-auto-approve")
		e.write("20s", shape(4<<30))
		e.refused([]string{"maximums"}, "apply", "-auto-approve")
	})
	if e.ids()["vm"] != id {
		t.Error("the machine was replaced")
	}
	e.write("20s", shape(1<<30))
	e.gone(0)
}

// F-03: following the recovery advice for an origin that Virtax does not report.
func TestF03_ImportedOrigin(t *testing.T) {
	e := setup(t, double.Faults{})
	original := vm("") + point(`revision = "r1"`) + fork(fromPoint, ofPoint)
	e.write("20s", original)
	e.must("apply", "-auto-approve")
	was := e.ids()
	for address, name := range map[string]string{"virtax_machine.fork": "fork", "virtax_point.warm": "warm", "virtax_disk.clone": "clone", "virtax_disk.boot": "boot", "virtax_machine.vm": "vm"} {
		e.must("state", "rm", address)
		e.must("import", address, was[name])
	}
	noImage := strings.Replace(vm(""), `image        = "registry.example/redis"`, "", 1)
	kept := noImage + point("") + fork("", "")
	// One origin at a time, since a CLI stops at the first refusal upstream.
	for want, body := range map[string]string{
		"Imported disk has unknown origin":        original,
		"Refusing to replace an imported point":   noImage + point(`revision = "r1"`) + fork("", ""),
		"Refusing to replace an imported machine": noImage + point("") + fork("", ofPoint),
	} {
		e.write("20s", body)
		e.still(func() {
			e.refused([]string{want, "Omit"}, "plan")
			e.refused([]string{want}, "apply", "-auto-approve")
		})
	}
	// Leaving out what cannot be verified keeps every object as it is.
	e.write("20s", kept)
	e.converged()
	e.must("apply", "-auto-approve")
	if now := e.ids(); fmt.Sprint(now) != fmt.Sprint(was) {
		t.Errorf("import changed the objects: %v, before %v", now, was)
	}
	// Refreshes and applies in between do not lose the protection.
	e.write("20s", noImage+point(`revision = "r2"`)+fork("", ""))
	e.still(func() { e.refused([]string{"imported point"}, "plan") })
	// The advice of the diagnostic: match, destroy on purpose, restore, apply.
	e.write("20s", kept)
	e.must("destroy", "-auto-approve", "-target=virtax_machine.fork")
	e.write("20s", noImage+point("")+fork("", ofPoint))
	e.must("apply", "-auto-approve")
	e.converged()
	e.gone(0)
}

// F-03: arguments that Virtax does report must not replace an import either.
func TestF03_ImportedMismatch(t *testing.T) {
	e := setup(t, double.Faults{})
	body := func(network, machine string) string {
		return "resource \"virtax_network\" \"net\" {\n resource_key = \"net\"\n name = \"net\"\n " + network + "\n}\n" + vm(machine)
	}
	right := body(`range = "10.1.0.0/24"`, "  network_id = virtax_network.net.id\n  max_cpus = 4")
	e.write("20s", right)
	e.must("apply", "-auto-approve")
	was := e.ids()
	for address, name := range map[string]string{"virtax_network.net": "net", "virtax_machine.vm": "vm"} {
		e.must("state", "rm", address)
		e.must("import", address, was[name])
	}
	e.converged()
	e.still(func() {
		e.write("20s", body("", "  max_cpus = 8"))
		e.refused([]string{`range: the object has "10.1.0.0/24"`, "max_cpus: the machine has 4", "network_id: the object has"}, "apply", "-auto-approve")
	})
	e.write("20s", right)
	e.converged()
	e.gone(0)
}

// F-03: the same protection for import blocks, where import and plan are one step.
func TestF03_ImportBlock(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", vm("")+point(`revision = "r1"`))
	e.must("apply", "-auto-approve")
	id := e.ids()["warm"]
	e.must("state", "rm", "virtax_point.warm")
	block := "import {\n to = virtax_point.warm\n id = \"" + id + "\"\n}\n"
	e.write("20s", vm("")+point(`revision = "r1"`)+block)
	e.still(func() { e.refused([]string{"imported point"}, "apply", "-auto-approve") })
	e.write("20s", vm("")+point("")+block)
	e.still(func() { e.must("apply", "-auto-approve") })
	e.converged()
	e.gone(0)
}

// F-04: apply.rs lets a machine on a dead worker be removed without its word.
func TestF04_Destroy(t *testing.T) {
	for name, f := range map[string]double.Faults{"dead worker": {WorkerDead: true}, "slow worker": {WorkersSlow: true}} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, double.Faults{})
			e.write("8s", vm(""))
			e.must("apply", "-auto-approve")
			e.set(func(now *double.Faults) { *now = f })
			e.gone(0)
		})
	}
}

// F-04: a machine that may still run is never dropped from state.
func TestF04_StuckMachineStaysTracked(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("4s", vm(""))
	e.must("apply", "-auto-approve")
	e.set(func(f *double.Faults) { f.ReadyAfter = 1000 })
	e.refused([]string{"PHASE_RUNNING"}, "destroy", "-auto-approve")
	e.held("virtax_machine.vm", 2)
	e.set(func(f *double.Faults) { f.ReadyAfter = 0 })
	e.gone(0)
}

// F-05: refused before anything changes, and possible with a key of its own.
func TestF05_CreateBeforeDestroy(t *testing.T) {
	e := setup(t, double.Faults{})
	body := func(key, revision string) string {
		return vm("") + strings.Replace(point("revision = \""+revision+"\"\n  lifecycle { create_before_destroy = true }"), `resource_key = "warm"`, `resource_key = "`+key+`"`, 1)
	}
	e.write("20s", body("warm", "r1"))
	e.must("apply", "-auto-approve")
	e.write("20s", body("warm", "r2"))
	e.still(func() {
		e.refused([]string{"create_before_destroy", "its own resource_key", e.ids()["warm"]}, "apply", "-auto-approve")
	})
	e.write("20s", body("warm-r2", "r2"))
	e.must("apply", "-auto-approve")
	e.converged()
	e.gone(0)
}

// F-06: the reply is lost and the change is agreed later.
func TestF06_LostReply(t *testing.T) {
	e := setup(t, double.Faults{LoseCreate: true, CommitDelay: 3 * time.Second})
	e.write("20s", empty)
	e.must("apply", "-auto-approve")
	e.held("virtax_disk.data", 1)
	if n := e.WriteCount("Disk/Create"); n != 1 {
		t.Errorf("%d creates were sent", n)
	}
	e.gone(0)
}

// F-06: an answer that never comes is reported, not repeated.
func TestF06_UnknownOutcome(t *testing.T) {
	e := setup(t, double.Faults{LoseCreate: true, CommitDelay: 7 * time.Second})
	e.write("6s", empty)
	e.refused([]string{"outcome unknown", "creation_id", "No create retry was sent"}, "apply", "-auto-approve")
	if n := e.WriteCount("Disk/Create"); n != 1 {
		t.Errorf("%d creates were sent", n)
	}
	for e.Count() == 0 {
		time.Sleep(100 * time.Millisecond)
	}
	// The object shows up later. The next apply names it instead of making another.
	id := e.ids()["data"]
	e.write("20s", empty)
	e.still(func() { e.refused([]string{id, "import"}, "apply", "-auto-approve") })
	e.write("20s", strings.Replace(empty, "empty        = true", "", 1))
	e.must("import", "virtax_disk.data", id)
	e.converged()
	e.gone(0)
}

func TestF06_Leader(t *testing.T) {
	e := setup(t, double.Faults{NoLeader: 3})
	e.write("20s", empty)
	e.must("apply", "-auto-approve")
	if n := e.WriteCount("Disk/Create"); n != 1 {
		t.Errorf("%d creates were executed", n)
	}
	// Changes and removals wait for a leader as well.
	e.set(func(f *double.Faults) { f.NoLeader = 2 })
	e.write("20s", strings.Replace(empty, `"data"`+"\n  empty", `"other"`+"\n  empty", 1))
	e.must("apply", "-auto-approve")
	e.set(func(f *double.Faults) { f.NoLeader = 2 })
	e.gone(0)
	e.set(func(f *double.Faults) { f.NoLeader = 1000 })
	e.refused([]string{"no leader right now", "Nothing was changed"}, "apply", "-auto-approve")
	if e.Count() != 0 {
		t.Error("something was made without a leader")
	}
}

func TestF06_BusyDisk(t *testing.T) {
	e := setup(t, double.Faults{BusyDisk: 2})
	e.write("20s", vm("")+point("")+fork(fromPoint, ofPoint))
	e.must("apply", "-auto-approve")
	e.converged()
	e.gone(0)
}

// F-07: diagnostics let the user act. No server text ever shows: see report.
func TestF07_Diagnostics(t *testing.T) {
	e := setup(t, double.Faults{NoRoom: true})
	e.write("20s", vm(""))
	e.refused([]string{"no worker has room", "memory_bytes"}, "apply", "-auto-approve")
	e.set(func(f *double.Faults) { f.NoRoom = false })
	net := func(name string) string {
		return "resource \"virtax_network\" \"" + name + "\" {\n resource_key = \"" + name + "\"\n name = \"" + name + "\"\n range = \"10.0.0.0/16\"\n}\n"
	}
	e.write("20s", vm("")+net("a"))
	e.must("apply", "-auto-approve")
	e.write("20s", vm("")+net("a")+net("b"))
	e.refused([]string{"range overlaps"}, "apply", "-auto-approve")
	e.gone(0)
}

func TestF08_LimitsAtPlan(t *testing.T) {
	e := setup(t, double.Faults{})
	many := "labels = {"
	for i := range 62 {
		many += fmt.Sprintf("\n k%d = \"x\"", i)
	}
	for want, body := range map[string]string{
		"name can have at most 128":         strings.Replace(empty, `name         = "data"`, `name         = "`+strings.Repeat("é", 129)+`"`, 1),
		"resource_key can have at most 255": strings.Replace(empty, `resource_key = "data"`, `resource_key = "`+strings.Repeat("k", 256)+`"`, 1),
		"label key can have at most 63":     strings.Replace(empty, "empty ", `labels = { "`+strings.Repeat("k", 64)+"\" = \"x\" }\n  empty ", 1),
		"can have at most 255":              strings.Replace(empty, "empty ", `labels = { k = "`+strings.Repeat("x", 256)+"\" }\n  empty ", 1),
		"at most 61, not 62":                strings.Replace(empty, "empty ", many+"\n}\n  empty ", 1),
	} {
		e.write("20s", body)
		e.refused([]string{want}, "plan")
	}
	// Exactly at the limit is fine for the server too.
	e.write("20s", strings.Replace(empty, `name         = "data"`, `name         = "`+strings.Repeat("é", 128)+`"`, 1))
	e.must("apply", "-auto-approve")
	e.gone(0)
}

// F-09: power is not managed, so a stopped machine is a warning and not a change.
func TestF09_StoppedMachine(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", vm(""))
	e.must("apply", "-auto-approve")
	if out := e.must("plan"); strings.Contains(out, "needs attention") {
		t.Error("warning about a healthy machine")
	}
	e.Lock()
	for _, o := range e.Machines {
		o.Phase, o.Wanted = v.Phase_PHASE_STOPPED, v.Phase_PHASE_STOPPED
	}
	e.Unlock()
	if out := flat(e.must("plan")); !strings.Contains(out, "PHASE_STOPPED, not running") {
		t.Error("the workload is down and the plan does not say so")
	}
	e.gone(0)
}

// F-10: a plaintext remote address is refused, with the ways around it.
func TestF10_PlaintextRemote(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", empty)
	for _, api := range []string{"10.0.0.2", "control.internal", "http://api.example.org"} {
		e.extra = []string{"VIRTAX_API=" + api}
		e.refused([]string{"without TLS", "cluster.api", "tunnel"}, "plan")
	}
}

// F-14: only Virtax can say that an object is gone.
func TestF14_Absence(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", empty)
	e.must("apply", "-auto-approve")
	e.set(func(f *double.Faults) { f.BareNotFound = true })
	e.refused([]string{"not proof that the object is gone"}, "apply", "-auto-approve")
	e.refused([]string{"not proof that the object is gone"}, "destroy", "-auto-approve")
	e.held("virtax_disk.data", 1)
	// A node that trails the leader says NoSuchDisk once.
	e.set(func(f *double.Faults) { f.BareNotFound, f.StaleGets = false, 1 })
	e.converged()
	// Removed by somebody else: confirmed, and made again.
	e.Lock()
	clear(e.Disks)
	e.Unlock()
	if a := e.actions()["virtax_disk.data"]; len(a) != 1 || a[0] != "create" {
		t.Errorf("a removed disk plans %v", a)
	}
	e.must("apply", "-auto-approve")
	e.gone(0)
}

func TestStateSurvivesRefusedAccess(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", vm(""))
	e.must("apply", "-auto-approve")
	before := e.must("state", "pull")
	for _, code := range []codes.Code{codes.PermissionDenied, codes.Unavailable} {
		e.set(func(f *double.Faults) { f.Deny = code })
		e.refused([]string{code.String()}, "apply", "-auto-approve")
		e.refused([]string{code.String()}, "destroy", "-auto-approve")
	}
	e.set(func(f *double.Faults) { f.Deny = codes.OK })
	if after := e.must("state", "pull"); after != before {
		t.Error("a refused call changed the state")
	}
	e.converged()
	e.gone(0)
}

// Positive controls.

func TestP01_AsyncLifecycleAndDestroyOrder(t *testing.T) {
	e := setup(t, double.Faults{ReadyAfter: 2})
	body := vm("") + point("") + fork(fromPoint, ofPoint)
	e.write("20s", body)
	e.must("apply", "-auto-approve")
	e.converged()
	// Renaming the source must not recapture or refork.
	e.write("20s", strings.Replace(body, `name         = "vm"`, `name         = "renamed"`, 1))
	if a := e.actions(); len(a) != 1 || a["virtax_machine.vm"][0] != "update" {
		t.Errorf("rename cascades: %v", a)
	}
	e.gone(0)
}

func TestP02_ForeignObjectsSurvive(t *testing.T) {
	e := setup(t, double.Faults{})
	labels := map[string]string{"stack_id": "other", "resource_key": "data", "creation_id": "x"}
	e.Disks["foreign"] = &v.Disk{Id: "foreign", Name: "data", Size: 1 << 30, Ready: true, Labels: labels}
	e.Disks["frozen"] = &v.Disk{Id: "frozen", Size: 1 << 30, Ready: true, Frozen: true, Labels: map[string]string{"stack_id": "audit", "resource_key": "data"}}
	before := proto.Clone(e.Disks["foreign"])
	e.write("20s", empty)
	for _, id := range []string{"foreign", "frozen"} {
		e.refused(nil, "import", "virtax_disk.data", id)
	}
	e.Lock()
	delete(e.Disks, "frozen")
	e.Unlock()
	e.must("apply", "-auto-approve")
	e.gone(1)
	if !proto.Equal(before, e.Disks["foreign"]) {
		t.Error("a foreign disk was changed")
	}
}

func TestP03_KeyStaysOutOfLogsAndState(t *testing.T) {
	e := setup(t, double.Faults{FailImages: "typo"})
	const canary = "canary-7f3a"
	e.extra = []string{"VIRTAX_API_KEY=" + canary, "TF_LOG=TRACE", "GRPC_GO_LOG_SEVERITY_LEVEL=info", "GRPC_GO_LOG_VERBOSITY_LEVEL=99"}
	e.write("20s", empty+fmt.Sprintf(image, "typo"))
	trace, _ := e.command("apply", "-auto-approve").CombinedOutput() // too long to report
	if len(trace) < 1000 || strings.Contains(string(trace), canary) {
		t.Error("the API key is in the trace log, or there is no trace")
	}
	state, _ := os.ReadFile(filepath.Join(e.dir, "terraform.tfstate"))
	if len(state) == 0 || strings.Contains(string(state), canary) || strings.Contains(string(state), double.Private) {
		t.Error("the API key or server text is in the state")
	}
}
