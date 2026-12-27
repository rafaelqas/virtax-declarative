// Package acceptance drives the built provider through a real CLI against the
// double in internal/double. Nothing leaves loopback.
//
//	VIRTAX_TEST_CLI=tofu      go test -count=1 ./internal/acceptance
//	VIRTAX_TEST_CLI=terraform VIRTAX_TEST_ADDR=::1 go test -count=1 ./internal/acceptance
//
// The provider only dials port 7400 on loopback, so one run per address.
// VIRTAX_TEST_PROVIDER=FILE tests that binary instead of building one.
// VIRTAX_TEST_COVER=DIR collects coverage of the plugin processes in DIR.
package acceptance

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

	"virtax-declarative/internal/double"
)

var cli, addr, mirror string

func TestMain(t *testing.M) {
	cli, addr = os.Getenv("VIRTAX_TEST_CLI"), os.Getenv("VIRTAX_TEST_ADDR")
	if addr == "" {
		addr = "127.0.0.1"
	}
	if cli == "" {
		os.Exit(t.Run())
	}
	if cli != "tofu" && cli != "terraform" {
		panic("unknown VIRTAX_TEST_CLI")
	}
	dir, err := os.MkdirTemp("", "virtax-acceptance")
	if err != nil {
		panic(err)
	}
	mirror = filepath.Join(dir, "mirror")
	bin := filepath.Join(mirror, "registry.terraform.io", "virtax-declarative", "virtax", "0.1.1", runtime.GOOS+"_"+runtime.GOARCH, "terraform-provider-virtax_v0.1.1")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	args := []string{"build", "-o", bin}
	if os.Getenv("VIRTAX_TEST_COVER") != "" {
		args = append(args, "-cover", "-coverpkg=virtax-declarative,virtax-declarative/internal/client,virtax-declarative/internal/provider,virtax-declarative/internal/resources")
	}
	if built := os.Getenv("VIRTAX_TEST_PROVIDER"); built != "" {
		raw, err := os.ReadFile(built)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(bin), 0700)
		}
		if err == nil {
			err = os.WriteFile(bin, raw, 0700)
		}
		if err != nil {
			panic(err)
		}
	} else if out, err := exec.Command("go", append(args, "../..")...).CombinedOutput(); err != nil {
		panic(string(out))
	}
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
	t.Helper()
	if cli == "" {
		t.Skip("set VIRTAX_TEST_CLI=tofu or terraform to run against the local gRPC double")
	}
	s := double.New()
	s.Faults = f
	var err error
	for range 50 { // the previous test may still be releasing the port
		if err = s.Listen(addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	must(t, err)
	t.Cleanup(s.Close)
	e := &env{T: t, Server: s, dir: t.TempDir()}
	rc := fmt.Sprintf("provider_installation {\n filesystem_mirror {\n path = %q\n }\n}\n", filepath.ToSlash(mirror))
	must(t, os.WriteFile(filepath.Join(e.dir, "local.rc"), []byte(rc), 0600))
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) raw(body string) {
	must(e.T, os.WriteFile(filepath.Join(e.dir, "main.tf"), []byte(body), 0600))
}

// write replaces the configuration and installs the provider on first use.
func (e *env) write(timeout, body string) {
	e.Helper()
	e.raw(`terraform {
  required_providers {
    virtax = { source = "registry.terraform.io/virtax-declarative/virtax" }
  }
}
provider "virtax" {
  stack_id = "audit"
  timeout  = "` + timeout + `"
}
` + body)
	if _, err := os.Stat(filepath.Join(e.dir, ".terraform")); err != nil {
		e.must("init")
	}
}

var space = regexp.MustCompile(`[\s│╷╵]+`)

func flat(s string) string { return space.ReplaceAllString(s, " ") }

func (e *env) command(args ...string) *exec.Cmd {
	cmd := exec.Command(cli, args...)
	cmd.Dir = e.dir
	for _, kv := range os.Environ() {
		u := strings.ToUpper(kv)
		if !strings.HasPrefix(u, "TF_") && !strings.HasPrefix(u, "TOFU_") && !strings.HasPrefix(u, "VIRTAX_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "VIRTAX_API="+addr, "TF_CLI_CONFIG_FILE="+filepath.Join(e.dir, "local.rc"), "TF_INPUT=0", "TF_CLI_ARGS=-no-color", "CHECKPOINT_DISABLE=1", "TF_VAR_stack_id=local-fixture")
	if dir := os.Getenv("VIRTAX_TEST_COVER"); dir != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+dir)
	}
	cmd.Env = append(cmd.Env, e.extra...)
	return cmd
}

func (e *env) report(args []string, code int, text string) {
	e.Helper()
	note := ""
	for _, word := range []string{"Error:", "Warning:"} {
		if i := strings.Index(text, word); i >= 0 {
			note = fmt.Sprintf(": %.420s", flat(text[i:]))
			break
		}
	}
	e.Logf("%s %s → exit %d%s", cli, strings.Join(args, " "), code, note)
	if strings.Contains(text, double.Private) {
		e.Errorf("%v shows text written by the server", args)
	}
}

func (e *env) run(args ...string) (int, string) {
	e.Helper()
	cmd := e.command(args...)
	b, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		e.Fatal(err)
	}
	e.report(args, cmd.ProcessState.ExitCode(), string(b))
	return cmd.ProcessState.ExitCode(), string(b)
}

func (e *env) must(args ...string) string {
	e.Helper()
	code, out := e.run(args...)
	if code != 0 {
		e.Fatalf("unexpected failure: %s", out)
	}
	return out
}

// refused runs a command that has to fail and to say every one of words.
func (e *env) refused(words []string, args ...string) {
	e.Helper()
	code, out := e.run(args...)
	if code != 1 {
		e.Errorf("%v: exit %d, want 1", args, code)
	}
	out = strings.ToLower(flat(out))
	for _, word := range words {
		if !strings.Contains(out, strings.ToLower(word)) {
			e.Errorf("%v does not mention %q", args, word)
		}
	}
}

func (e *env) apply() int      { e.Helper(); code, _ := e.run("apply", "-auto-approve"); return code }
func (e *env) tracked() string { _, out := e.run("state", "list"); return strings.TrimSpace(out) }

// held fails unless the state knows address and the server has n objects.
func (e *env) held(address string, n int) {
	e.Helper()
	if !strings.Contains(e.tracked(), address) {
		e.Errorf("ORPHAN: server holds %d object(s), state has no %s", e.Count(), address)
	}
	if e.Count() != n {
		e.Errorf("server holds %d object(s), want %d", e.Count(), n)
	}
}

// gone destroys everything and fails if the server still holds more than left.
func (e *env) gone(left int) {
	e.Helper()
	e.must("destroy", "-auto-approve")
	if e.Count() != left {
		e.Errorf("LEAK: destroy exits 0 with %d object(s) on the server, want %d", e.Count(), left)
	}
}

func (e *env) set(change func(*double.Faults)) { e.Lock(); change(&e.Faults); e.Unlock() }

func (e *env) writes() int { e.Lock(); defer e.Unlock(); return len(e.Writes) }

// still fails if op changes anything on the server.
func (e *env) still(op func()) {
	e.Helper()
	before := e.writes()
	op()
	if after := e.writes(); after != before {
		e.Errorf("%d write(s) reached the server, want none", after-before)
	}
}

// actions returns the planned actions per address.
func (e *env) actions() map[string][]string {
	e.Helper()
	e.must("plan", "-out=p")
	_, out := e.run("show", "-json", "p")
	var doc struct {
		Changes []struct {
			Address string
			Change  struct{ Actions []string }
		} `json:"resource_changes"`
	}
	must(e.T, json.NewDecoder(strings.NewReader(out[strings.Index(out, "{\""):])).Decode(&doc))
	got := map[string][]string{}
	for _, x := range doc.Changes {
		if x.Change.Actions[0] != "no-op" {
			got[x.Address] = x.Change.Actions
		}
	}
	return got
}

func (e *env) converged() {
	e.Helper()
	if a := e.actions(); len(a) != 0 {
		e.Errorf("not converged, next plan wants %v", a)
	}
}

// ids maps the name of every object to its ID.
func (e *env) ids() map[string]string {
	e.Lock()
	defer e.Unlock()
	out := map[string]string{}
	for id, o := range e.Networks {
		out[o.Name] = id
	}
	for id, o := range e.Disks {
		out[o.Name] = id
	}
	for id, o := range e.Machines {
		out[o.Name] = id
	}
	for id, o := range e.Points {
		out[o.Name] = id
	}
	return out
}
