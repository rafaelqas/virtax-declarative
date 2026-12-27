//go:build audit

// Package repro holds audit reproductions. Every TestF* asserts the behaviour
// the provider SHOULD have, so it FAILS on the audited commit and becomes a
// regression test once fixed. TestP* are positive controls and must pass.
//
//	AUDIT_CLI=tofu      go test -tags audit -count=1 -v ./audit/repro
//	AUDIT_CLI=terraform AUDIT_ADDR=::1 go test -tags audit -count=1 -v ./audit/repro
//
// The provider only dials port 7400 on loopback, so one run per address.
package repro

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"virtax-declarative/audit/double"
	c "virtax-declarative/internal/proto/cluster"
	v "virtax-declarative/internal/proto/machine"
)

var cli, addr, rc string

func TestMain(t *testing.M) {
	cli, addr = os.Getenv("AUDIT_CLI"), os.Getenv("AUDIT_ADDR")
	if cli == "" {
		cli = "tofu"
	}
	if addr == "" {
		addr = "127.0.0.1"
	}
	dir, err := os.MkdirTemp("", "virtax-audit")
	if err != nil {
		panic(err)
	}
	bin := filepath.Join(dir, "terraform-provider-virtax")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		panic(string(out))
	}
	rc = filepath.Join(dir, "dev.rc")
	os.WriteFile(rc, []byte(fmt.Sprintf("provider_installation {\n dev_overrides {\n \"registry.terraform.io/virtax-declarative/virtax\" = %q\n }\n direct {}\n}\n", filepath.ToSlash(dir))), 0600)
	code := t.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	*testing.T
	*double.Server
	dir   string
	extra []string
}

func setup(t *testing.T, f double.Faults) *env {
	s := double.New()
	s.Faults = f
	var err error
	for range 50 { // the previous test may still be releasing the port
		if err = s.Listen(addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &env{T: t, Server: s, dir: t.TempDir()}
}

func (e *env) write(timeout, body string) {
	head := `terraform {
  required_providers {
    virtax = { source = "registry.terraform.io/virtax-declarative/virtax" }
  }
}
provider "virtax" {
  stack_id = "audit"
  timeout  = "` + timeout + `"
}
`
	if err := os.WriteFile(filepath.Join(e.dir, "main.tf"), []byte(head+body), 0600); err != nil {
		e.Fatal(err)
	}
}

var space = regexp.MustCompile(`[\s│╷╵]+`)

func (e *env) run(args ...string) (int, string) {
	e.Helper()
	cmd := exec.Command(cli, args...)
	cmd.Dir = e.dir
	for _, kv := range os.Environ() {
		u := strings.ToUpper(kv)
		if !strings.HasPrefix(u, "TF_") && !strings.HasPrefix(u, "TOFU_") && !strings.HasPrefix(u, "VIRTAX_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "VIRTAX_API="+addr, "TF_CLI_CONFIG_FILE="+rc, "TF_INPUT=0", "TF_CLI_ARGS=-no-color", "CHECKPOINT_DISABLE=1")
	cmd.Env = append(cmd.Env, e.extra...)
	b, _ := cmd.CombinedOutput()
	text := string(b)
	if i := strings.Index(text, "Error:"); i >= 0 {
		e.Logf("%s %s → exit %d: %.420s", cli, strings.Join(args, " "), cmd.ProcessState.ExitCode(), space.ReplaceAllString(text[i:], " "))
	} else {
		e.Logf("%s %s → exit %d", cli, strings.Join(args, " "), cmd.ProcessState.ExitCode())
	}
	return cmd.ProcessState.ExitCode(), text
}

func (e *env) apply() int { code, _ := e.run("apply", "-auto-approve"); return code }
func (e *env) must(args ...string) string {
	e.Helper()
	code, out := e.run(args...)
	if code != 0 {
		e.Fatalf("setup step failed: %s", out)
	}
	return out
}
func (e *env) tracked() string { _, out := e.run("state", "list"); return strings.TrimSpace(out) }

// actions returns the planned actions per address.
func (e *env) actions() map[string][]string {
	e.must("plan", "-out=p")
	_, out := e.run("show", "-json", "p")
	var doc struct {
		Changes []struct {
			Address string
			Change  struct{ Actions []string }
		} `json:"resource_changes"`
	}
	if i := strings.Index(out, "{\""); i >= 0 {
		out = out[i:]
	}
	if err := json.NewDecoder(strings.NewReader(out)).Decode(&doc); err != nil {
		e.Fatal(err)
	}
	got := map[string][]string{}
	for _, x := range doc.Changes {
		if x.Change.Actions[0] != "no-op" {
			got[x.Address] = x.Change.Actions
		}
	}
	return got
}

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

const fork = `
resource "virtax_point" "warm" {
  resource_key = "warm"
  name         = "warm"
  machine_id   = virtax_machine.vm.id
  %s
}
resource "virtax_disk" "clone" {
  resource_key = "clone"
  name         = "clone"
  copy_from    = virtax_point.warm.disks["boot"]
}
resource "virtax_machine" "fork" {
  resource_key = "fork"
  name         = "fork"
  disk_id      = virtax_disk.clone.id
  point_id     = virtax_point.warm.id
}
`

// F-01: a wrong image tag is accepted by Virtax and fails while it is pulled.
func TestF01a_FailedImageStaysManaged(t *testing.T) {
	e := setup(t, double.Faults{FailImages: "typo"})
	e.write("20s", fmt.Sprintf(image, "typo"))
	if e.apply() == 0 {
		t.Fatal("setup: the image should fail")
	}
	if e.tracked() == "" {
		t.Errorf("ORPHAN: server holds %d object(s), state is empty", e.Count())
	}
	e.write("20s", fmt.Sprintf(image, "redis"))
	if e.apply() != 0 {
		t.Error("STUCK: correcting the image does not converge")
	}
	e.run("destroy", "-auto-approve")
	if k := e.Count(); k != 0 {
		t.Errorf("LEAK: destroy succeeded with %d object(s) left on the server", k)
	}
}

// F-01: one Unavailable answer while polling a healthy object.
func TestF01b_TransientPollErrorIsTolerated(t *testing.T) {
	e := setup(t, double.Faults{ReadyAfter: 2, FailGets: 1})
	e.write("20s", empty)
	code := e.apply()
	if code != 0 {
		t.Error("one transient Get error failed a create with 20s of budget left")
	}
	if e.tracked() == "" {
		t.Errorf("ORPHAN: server holds %d object(s), state is empty", e.Count())
	}
}

// F-01: a create that outlives provider.timeout.
func TestF01c_TimeoutKeepsObjectInState(t *testing.T) {
	e := setup(t, double.Faults{NeverReady: true})
	e.write("2s", empty)
	e.apply()
	if e.tracked() == "" {
		t.Errorf("ORPHAN: server holds %d object(s), state is empty", e.Count())
	}
	code, _ := e.run("destroy", "-auto-approve")
	if k := e.Count(); code == 0 && k != 0 {
		t.Errorf("LEAK: destroy exits 0 with %d object(s) left on the server", k)
	}
}

// F-02: Virtax rounds the memory maximum down to a 128 MiB step.
func TestF02_MaxMemoryRounding(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", vm("  memory_bytes = 1073741824\n  max_memory_bytes = 1600000000"))
	if e.apply() != 0 {
		t.Error("valid max_memory_bytes is rejected after the machine was created")
	}
	for addr, a := range e.actions() {
		t.Errorf("NO CONVERGENCE: next plan wants %v on %s", a, addr)
	}
}

// F-03: following the provider's own recovery advice for a fork.
func TestF03_ImportedForkIsNotReplaced(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", vm("")+fmt.Sprintf(fork, `revision = "r1"`))
	e.must("apply", "-auto-approve")
	ids := map[string]string{}
	e.Lock()
	for id, o := range e.Machines {
		ids[o.Name] = id
	}
	for id := range e.Points {
		ids["point"] = id
	}
	e.Unlock()
	e.must("state", "rm", "virtax_machine.fork")
	e.must("import", "virtax_machine.fork", ids["fork"])
	if a := e.actions()["virtax_machine.fork"]; len(a) != 0 {
		t.Errorf("DESTRUCTIVE: importing the running fork plans %v", a)
	}
	e.must("state", "rm", "virtax_point.warm")
	e.must("import", "virtax_point.warm", ids["point"])
	if a := e.actions()["virtax_point.warm"]; len(a) != 0 {
		t.Errorf("DESTRUCTIVE: importing the Point plans %v", a)
	}
}

// F-04: a machine on a dead worker can be removed, says apply.rs.
func TestF04_DestroyOnDeadWorker(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("5s", vm(""))
	e.must("apply", "-auto-approve")
	e.Lock()
	e.Faults.WorkerDead = true
	e.Unlock()
	if code, _ := e.run("destroy", "-auto-approve"); code != 0 {
		t.Errorf("destroy never succeeds, Remove calls sent: %d", e.WriteCount("Machine/Remove"))
	}
}

// F-05: standard lifecycle option.
func TestF05_CreateBeforeDestroy(t *testing.T) {
	e := setup(t, double.Faults{})
	body := vm("") + "resource \"virtax_point\" \"warm\" {\n resource_key = \"warm\"\n name = \"warm\"\n machine_id = virtax_machine.vm.id\n revision = \"%s\"\n lifecycle { create_before_destroy = true }\n}\n"
	e.write("20s", fmt.Sprintf(body, "r1"))
	e.must("apply", "-auto-approve")
	e.write("20s", fmt.Sprintf(body, "r2"))
	if e.apply() != 0 {
		t.Error("create_before_destroy can never replace a virtax resource")
	}
}

// F-06: the reply is lost and the change is agreed 1 s later.
func TestF06_ReconciliationWaitsForVisibility(t *testing.T) {
	e := setup(t, double.Faults{LoseCreate: true, CommitDelay: time.Second})
	e.write("20s", empty)
	start := time.Now()
	if e.apply() != 0 {
		t.Errorf("gave up after %s of a 20s budget, the object appeared afterwards", time.Since(start).Round(100*time.Millisecond))
	}
	time.Sleep(1200 * time.Millisecond)
	if e.tracked() == "" && e.Count() > 0 {
		t.Errorf("ORPHAN: server holds %d object(s), state is empty", e.Count())
	}
}

// F-06: NoLeader is a typed refusal that executed nothing. vx and the SDKs
// ask again for up to 10 s (client/src/wait.rs).
func TestF06b_NoLeaderIsRetried(t *testing.T) {
	e := setup(t, double.Faults{NoLeader: 1})
	e.write("20s", empty)
	if e.apply() != 0 {
		t.Error("a leader election of one call fails the apply as an unknown outcome")
	}
}

// F-07: diagnostics must let the user act.
func TestF07_DiagnosticsAreActionable(t *testing.T) {
	e := setup(t, double.Faults{NoRoom: true})
	e.write("20s", vm(""))
	_, out := e.run("apply", "-auto-approve")
	if out = strings.ToLower(space.ReplaceAllString(out, " ")); !strings.Contains(out, "room") && !strings.Contains(out, "capacity") {
		t.Error("NoRoom (ResourceExhausted) gives no hint about capacity")
	}
	e.Lock()
	e.Faults.NoRoom = false
	e.Unlock()
	e.write("20s", vm("  memory_bytes = 1073741824\n  max_memory_bytes = 2147483648"))
	e.must("apply", "-auto-approve")
	e.write("20s", vm("  memory_bytes = 1500000000\n  max_memory_bytes = 2147483648"))
	_, out = e.run("apply", "-auto-approve")
	if !strings.Contains(out, "128") {
		t.Error("NotAStep gives no hint about the 128 MiB step")
	}
}

// F-08: limits of apply.rs (LIMITS) are known before anything is created.
func TestF08_LimitsAreCheckedAtPlan(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", strings.Replace(empty, `name         = "data"`, `name         = "`+strings.Repeat("n", 129)+`"`, 1))
	if code, _ := e.run("plan"); code == 0 {
		t.Error("a 129 character name passes plan and fails in the middle of apply")
	}
}

// F-09: a machine that was stopped outside is not reported.
func TestF09_StoppedMachineIsDrift(t *testing.T) {
	e := setup(t, double.Faults{})
	e.write("20s", vm(""))
	e.must("apply", "-auto-approve")
	e.Lock()
	for _, o := range e.Machines {
		o.Phase, o.Wanted = v.Phase_PHASE_STOPPED, v.Phase_PHASE_STOPPED
	}
	e.Unlock()
	if code, _ := e.run("plan", "-detailed-exitcode"); code != 2 {
		t.Errorf("the workload is down and plan -detailed-exitcode answers %d (no changes)", code)
	}
}

// Positive controls.

func TestP01_AsyncLifecycleAndDestroyOrder(t *testing.T) {
	e := setup(t, double.Faults{ReadyAfter: 2})
	e.write("20s", vm("")+fmt.Sprintf(fork, ""))
	e.must("apply", "-auto-approve")
	if a := e.actions(); len(a) != 0 {
		t.Errorf("not idempotent: %v", a)
	}
	// Renaming the source must not recapture or refork.
	e.write("20s", strings.Replace(vm("")+fmt.Sprintf(fork, ""), `name         = "vm"`, `name         = "renamed"`, 1))
	if a := e.actions(); len(a) != 1 || a["virtax_machine.vm"][0] != "update" {
		t.Errorf("rename cascades: %v", a)
	}
	e.must("destroy", "-auto-approve")
	if e.Count() != 0 {
		t.Errorf("%d objects left", e.Count())
	}
}

func TestP02_ForeignObjectsSurvive(t *testing.T) {
	e := setup(t, double.Faults{})
	labels := map[string]string{"stack_id": "other", "resource_key": "data", "creation_id": "x"}
	e.Disks["foreign"] = &v.Disk{Id: "foreign", Name: "data", Size: 1 << 30, Ready: true, Labels: labels}
	e.Disks["frozen"] = &v.Disk{Id: "frozen", Size: 1 << 30, Ready: true, Frozen: true, Labels: map[string]string{"stack_id": "audit", "resource_key": "data"}}
	before := proto.Clone(e.Disks["foreign"])
	e.write("20s", empty)
	for _, id := range []string{"foreign", "frozen"} {
		if code, _ := e.run("import", "virtax_disk.data", id); code == 0 {
			t.Errorf("imported %s", id)
		}
	}
	delete(e.Disks, "frozen")
	e.must("apply", "-auto-approve")
	e.must("destroy", "-auto-approve")
	if e.Count() != 1 || !proto.Equal(before, e.Disks["foreign"]) {
		t.Error("a foreign disk was changed")
	}
}

func TestP03_KeyStaysOutOfLogsAndState(t *testing.T) {
	e := setup(t, double.Faults{})
	const canary = "canary-7f3a"
	e.extra = []string{"VIRTAX_API_KEY=" + canary, "TF_LOG=TRACE", "GRPC_GO_LOG_SEVERITY_LEVEL=info", "GRPC_GO_LOG_VERBOSITY_LEVEL=99"}
	e.write("20s", empty)
	if _, out := e.run("apply", "-auto-approve"); strings.Contains(out, canary) {
		t.Error("the API key is in the trace log")
	}
	state, _ := os.ReadFile(filepath.Join(e.dir, "terraform.tfstate"))
	if len(state) == 0 || strings.Contains(string(state), canary) {
		t.Error("the API key is in the state")
	}
}

var _ = c.Placed{}
