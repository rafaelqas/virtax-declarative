"""Verify the provider end to end.

Without --authorized-live this only builds, validates and plans. No cluster is contacted.

With it, real resources are made and destroyed on an authorized cluster that nobody else uses.
Every claim is checked against the server through the official vx client, not through the provider.
Nothing this run did not make is ever removed. See docs/demo.md for the procedure and recovery.

Exit status: 0 all claims proved, 1 failed, 2 wrong usage, 3 finished with a claim unproved.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess as sp
import sys
import time

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "evidence"
KINDS = {"network": "networks", "disk": "disks", "machine": "machines", "point": "points"}
# What an owner decides about an object. Phase, placement and readiness move on their own.
KEPT = ("name", "labels", "tags", "size", "frozen", "range", "of", "disks", "wanted")
# Arguments whose origin Virtax does not report, so an imported object has to leave them out.
ORIGINS = {
    "virtax_disk.base": "  image        = var.image\n",
    "virtax_disk.scratch": "  empty        = true\n",
    "virtax_disk.clone": '  copy_from    = virtax_point.warm.disks["boot"]\n',
    "virtax_machine.fork": "  point_id     = virtax_point.warm.id\n",
}
CLAIMS = {
    "planning-changes-nothing": "Planning changed nothing on the server",
    "continuity": "The fork resumed the running process and its memory",
    "source-continues": "The source process went on undisturbed",
    "memory-isolation": "Writes to memory after the fork stay on their side",
    "storage-isolation": "Writes to disk after the fork stay on their side",
    "no-change": "A second plan is empty",
    "state-survives-failures": "Refused, unreachable and rejected operations left state and server unchanged",
    "failed-create-tracked": "A create that failed after acceptance stayed in state and was removed",
    "interrupted-create-tracked": "An interrupted create stayed in state and was removed",
    "drift-repaired": "A change made outside was detected and repaired, as read from the server",
    "import-is-safe": "Importing never planned a replacement, and all seven objects were imported unchanged",
    "growth": "The server reports the larger disk under the same ID",
    "shrink-refused": "A shrink was refused and the server's size did not change",
    "cleanup": "The server holds exactly the objects it held before",
    "external-preserved": "The external objects are unchanged in every recorded field",
    "no-credential-written": "The API key is in no file this run wrote",
}
GIB = 1 << 30
# postgres:17.12, about 170 MB. The interrupted create needs an image that no worker has yet,
# or the disk may be done before Ctrl-C arrives. It is never started.
SLOW_IMAGE = "docker.io/library/postgres@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57"
VX_TIMEOUT = 120
POLL = 10  # seconds between looks at a server that is still cleaning up
CLEANUP_TRIES = 30
GUEST_FILE = "/var/lib/virtax-check"


class Failed(Exception):
    """A check did not hold. The message is safe to publish."""


def now():
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def api_allowed(api, tunnel):
    """TLS to a DNS name, or loopback when the caller says that a tunnel listens there."""
    return api in ("127.0.0.1", "::1") if tunnel else api.startswith("https://")


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


class Run:
    def __init__(self, args):
        self.args, self.live, self.cli = args, args.authorized_live, args.cli
        stamp = datetime.now(timezone.utc).strftime("%Y%m%dt%H%M%Sz")
        self.stack = f"{'live' if self.live else 'offline'}-{stamp}-{secrets.token_hex(4)}"
        self.work = OUTPUT / self.stack
        self.report = self.work / "report"    # fit to share
        self.private = self.work / "private"  # state, plans, inventories and CLI output: never share
        for path in (self.report, self.private):
            path.mkdir(parents=True)
        self.key = os.environ.get("VIRTAX_API_KEY", "") if self.live else ""
        self.env = {k: v for k, v in os.environ.items() if not k.upper().startswith(("TF_", "TOFU_", "VIRTAX_"))}
        self.env.update(TF_VAR_stack_id=self.stack, TF_INPUT="0", CHECKPOINT_DISABLE="1", TF_CLI_ARGS="-no-color",
                        VIRTAX_API=os.environ["VIRTAX_API"] if self.live else "127.0.0.1")
        if self.key:
            self.env["VIRTAX_API_KEY"] = self.key
        self.claims = {}
        self.made = {}  # ID to kind and role, of everything this run is known to have made
        self.baseline = None
        self.step, self.commands = "start", 0

    # Recording

    def redact(self, text):
        for secret in (self.key, self.env["VIRTAX_API"].removeprefix("https://").strip("/") if self.live else ""):
            if secret:
                text = text.replace(secret, "[redacted]")
        return text

    def record(self, what, **fields):
        row = json.dumps(dict(at=now(), step=self.step, what=what, **fields))
        row = self.redact(row)
        print(row, flush=True)
        with (self.report / "checks.jsonl").open("a", encoding="utf-8") as out:
            out.write(row + "\n")

    def save(self, name, value):
        path = self.private / name
        path.write_text(self.redact(json.dumps(value, indent=1, sort_keys=True)), encoding="utf-8")

    def require(self, held, message, **fields):
        if not held:
            self.record("failed: " + message, **fields)
            raise Failed(message)

    def prove(self, claim, **fields):
        assert claim in CLAIMS, claim
        self.claims.setdefault(claim, True)
        self.record("proved: " + CLAIMS[claim], claim=claim, **fields)

    def unproved(self, claim, why):
        self.claims[claim] = False
        self.record("NOT proved: " + CLAIMS[claim], claim=claim, why=why)

    # Commands

    def keep_output(self, argv, code, out, err):
        """Raw output stays private. The report only gets the command and its status."""
        self.commands += 1
        text = f"$ {' '.join(argv)}\nexit {code}\n--- stdout\n{out}\n--- stderr\n{err}\n"
        (self.private / f"{self.commands:03}.txt").write_text(self.redact(text), encoding="utf-8")
        self.record("command", command=" ".join(argv), code=code, output=f"{self.commands:03}.txt")

    def run(self, *argv, expected=0, check=True, env=None, timeout=1200):
        try:
            done = sp.run(argv, cwd=self.work, env={**self.env, **(env or {})}, stdin=sp.DEVNULL, capture_output=True,
                          encoding="utf-8", errors="replace", timeout=timeout)
        except sp.TimeoutExpired as late:
            text = [x.decode("utf-8", "replace") if isinstance(x, bytes) else x or "" for x in (late.stdout, late.stderr)]
            self.keep_output(argv, "timeout", *text)
            raise Failed(f"{' '.join(argv[:3])} did not finish in {timeout} s") from None
        self.keep_output(argv, done.returncode, done.stdout, done.stderr)
        if check:
            self.require(done.returncode == expected, f"{' '.join(argv[:3])} exited {done.returncode}, expected {expected}")
        return done

    def tf(self, *args, **kwargs):
        return self.run(self.cli, *args, **kwargs).stdout.strip()

    def vx(self, *args):
        return json.loads(self.run("vx", "--json", *args, timeout=VX_TIMEOUT).stdout)

    def output(self, name):
        return self.tf("output", "-raw", name)

    # The server, as vx reports it

    def inventory(self):
        """Every object the key can see. A Point's frozen disks carry no labels, so nothing is filtered."""
        seen = {}
        for kind, key in KINDS.items():
            for o in self.vx(kind, "list")[key]:
                seen[o["id"]] = {"kind": kind, **{k: o[k] for k in KEPT if o.get(k) not in (None, "", [], {}, False)}}
        return seen

    def difference(self, before, after):
        return {"added": sorted(after.keys() - before.keys()), "removed": sorted(before.keys() - after.keys()),
                "changed": sorted(k for k in before.keys() & after.keys() if before[k] != after[k])}

    def same(self, before, after, message):
        if before != after:
            self.require(False, message, difference=self.difference(before, after))

    def added(self, before, role):
        """Remember what appeared while one of our own applies ran."""
        after = self.inventory()
        for name, o in after.items():
            if name not in before and name not in self.made:
                self.made[name] = {"kind": o["kind"], "role": role}
        self.save("made.json", self.made)
        return after

    # State

    def state(self):
        """The meaning of the state: what is tracked and with which values.

        Serial, lineage and CLI version are bookkeeping. Phase is runtime.
        """
        doc = json.loads(self.tf("state", "pull"))
        out = {}
        for r in doc.get("resources", []):
            for i in r["instances"]:
                values = {k: v for k, v in i["attributes"].items() if k != "phase"}
                out[f"{r['type']}.{r['name']}"] = {"status": i.get("status"), "values": values}
        return out

    def plan(self, code, *args):
        """Plan, and check with the server that planning alone changes nothing."""
        before = self.inventory() if self.live else None
        self.tf("plan", "-detailed-exitcode", "-out=private/check.tfplan", *args, expected=code)
        doc = json.loads(self.tf("show", "-json", "private/check.tfplan"))
        changes = {r["address"]: r["change"]["actions"] for r in doc.get("resource_changes", [])
                   if r["change"]["actions"] != ["no-op"]}
        self.record("planned", changes=changes)
        if self.live:
            self.same(before, self.inventory(), "planning changed the server")
            self.prove("planning-changes-nothing")
        return changes

    def refused(self, message, *argv, env=None, says=None):
        """Run a command that has to fail. State and server must mean the same afterwards."""
        state, server = self.state(), self.inventory()
        done = self.run(self.cli, *argv, expected=1, env=env)
        if says:
            text = " ".join(re.sub(r"[│╷╵]", " ", done.stdout + done.stderr).split())
            self.require(says in text, message + ": refused for another reason")
        self.same(server, self.inventory(), message + ": the server changed")
        after = self.state()
        self.require(after == state, message + ": the state lost or changed something", difference=self.difference(state, after))
        self.record(message + ": refused, state and server unchanged")

    # The guest

    def guest(self, machine, *command):
        return self.run("vx", "machine", "exec", machine, "--timeout", "10s", "--", *command, check=False, timeout=60)

    def redis(self, machine, *command):
        done = self.guest(machine, "redis-cli", "--raw", *command)
        self.require(done.returncode == 0, "redis-cli failed in a guest")
        return done.stdout.strip()

    def process(self, machine):
        """Redis draws run_id at random when a process starts, so an equal one is the same process image."""
        for _ in range(30):
            done = self.guest(machine, "redis-cli", "--raw", "INFO", "server")
            info = dict(line.split(":", 1) for line in done.stdout.splitlines() if ":" in line)
            if done.returncode == 0 and info.get("run_id"):
                return info["run_id"].strip(), int(info.get("uptime_in_seconds", 0))
            time.sleep(1)
        raise Failed("Redis did not become ready")

    def write_file(self, machine, value):
        done = self.guest(machine, "sh", "-c", f"printf %s '{value}' > {GUEST_FILE} && sync")
        self.require(done.returncode == 0, "cannot write to a guest's disk")

    def read_file(self, machine):
        return self.guest(machine, "cat", GUEST_FILE).stdout.strip()

    # Procedure

    def prepare(self):
        self.step = "prepare"
        shutil.copyfile(ROOT / "examples/fork/main.tf", self.work / "main.tf")
        go_os, go_arch = (self.args.platform or self.host_platform()).split("_")
        mirror = self.private / "mirror"
        binary = mirror / f"registry.terraform.io/virtax-declarative/virtax/0.1.1/{go_os}_{go_arch}" / (
            "terraform-provider-virtax_v0.1.1" + (".exe" if go_os == "windows" else ""))
        binary.parent.mkdir(parents=True)
        if self.args.provider_binary:
            shutil.copyfile(self.args.provider_binary, binary)
            binary.chmod(0o700)
        else:
            sp.run(["go", "build", "-trimpath", "-o", binary, "."], cwd=ROOT, check=True)
        self.record("provider binary", sha256=hashlib.sha256(binary.read_bytes()).hexdigest(), prebuilt=bool(self.args.provider_binary))
        rc = self.work / "local.rc"
        rc.write_text("provider_installation {\n filesystem_mirror {\n path = " + json.dumps(mirror.as_posix()) + "\n }\n}\n",
                      encoding="utf-8")
        self.env["TF_CLI_CONFIG_FILE"] = str(rc)
        self.record("cli", version=self.tf("version").splitlines()[0])
        self.tf("init")
        self.tf("validate")
        schemas = json.loads(self.tf("providers", "schema", "-json"))["provider_schemas"]
        self.require(len(next(iter(schemas.values()))["resource_schemas"]) == 4, "expected four resource types")
        if self.live:
            self.look_around()
        changes = self.plan(2)
        self.require(len(changes) == 7 and all(a == ["create"] for a in changes.values()), "unexpected first plan")

    @staticmethod
    def host_platform():
        machine = os.environ.get("PROCESSOR_ARCHITECTURE", "") if os.name == "nt" else os.uname().machine
        arch = "arm64" if machine.lower() in ("arm64", "aarch64") else "amd64"
        return f"{ {'win32': 'windows', 'darwin': 'darwin'}.get(sys.platform, 'linux') }_{arch}"

    def look_around(self):
        self.step = "look around"
        version = json.loads(self.run("vx", "version", "--json").stdout)
        self.require(version["release"].lstrip("v") == "0.1.21", "expected vx 0.1.21")
        self.record("vx", release=version["release"], commit=version["commit"])
        first = self.inventory()
        time.sleep(min(POLL, 5))
        self.baseline = self.inventory()
        self.same(first, self.baseline, "the cluster is in use by somebody else. Use a dedicated one")
        self.save("baseline.json", self.baseline)
        present = {o["kind"] for o in self.baseline.values()}
        for kind in KINDS:
            if kind in self.args.without_sentinel:
                self.unproved("external-preserved", "run without an external " + kind)
            else:
                self.require(kind in present, f"make an external {kind} to watch over first, see docs/demo.md")
        self.record("baseline", objects=len(self.baseline), sha256=digest(self.baseline))

    def fork(self):
        self.step = "seed the source"
        before = self.inventory()
        self.tf("apply", "-auto-approve", "-target=virtax_machine.source")
        self.added(before, "example")
        source = self.output("source_id")
        run_id, _ = self.process(source)
        self.require(self.redis(source, "SET", "continuity", self.stack) == "OK", "cannot write to Redis")
        kind = self.guest(source, "stat", "-f", "-c", "%T", "/var/lib").stdout.strip()
        on_disk = kind not in ("", "tmpfs", "ramfs")
        self.record("guest storage", filesystem=kind)
        self.write_file(source, "captured")
        _, age = self.process(source)

        self.step = "fork"
        before = self.inventory()
        self.tf("apply", "-auto-approve")
        self.added(before, "example")
        fork = self.output("fork_id")
        state = self.state()
        ours, theirs = (state["virtax_machine." + name]["values"] for name in ("source", "fork"))
        for what in ("id", "disk_id", "address"):
            self.require(ours[what] != theirs[what], f"source and fork share their {what}")
        fork_id, _ = self.process(fork)
        self.require(fork_id == run_id, "the fork runs another process than the source")
        self.require(self.redis(fork, "GET", "continuity") == self.stack, "the fork lost the value in memory")
        self.require(self.read_file(fork) == "captured", "the fork's disk lacks the file written before the capture")
        self.prove("continuity", source=source, fork=fork, point=self.output("point_id"),
                   run_id_sha256=hashlib.sha256(run_id.encode()).hexdigest())

        self.step = "isolation"
        self.require(self.guest(source, "redis-cli", "--raw", "INFO", "server").returncode == 0,
                     "the source stopped answering after the fork")
        sides = {source: "from-source", fork: "from-fork"}
        for machine, value in sides.items():
            self.require(self.redis(machine, "SET", "divergence", value) == "OK", "cannot write after the fork")
            self.require(self.redis(machine, "SET", "only-" + value, "1") == "OK", "cannot write after the fork")
            self.write_file(machine, value)
        for machine, value in sides.items():
            other = next(v for v in sides.values() if v != value)
            self.require(self.redis(machine, "GET", "divergence") == value, "source and fork share memory")
            self.require(self.redis(machine, "EXISTS", "only-" + other) == "0", "source and fork share memory")
        self.prove("memory-isolation")
        # Each guest would read its own page cache even from a shared disk, so empty the caches first.
        dropped = all(self.guest(m, "sh", "-c", "sync && echo 3 > /proc/sys/vm/drop_caches").returncode == 0 for m in sides)
        for machine, value in sides.items():
            self.require(self.read_file(machine) == value, "source and fork share a disk")
        if dropped and on_disk:
            self.prove("storage-isolation")
        else:
            self.unproved("storage-isolation", "the guest cannot empty its page cache" if on_disk else "the file was not on a disk")
        again, later = self.process(source)
        self.require(again == run_id and later >= age, "the source process was restarted")
        self.prove("source-continues")
        self.require(self.plan(0) == {}, "the second plan is not empty")
        self.prove("no-change")

    def failures(self):
        self.step = "state survives failures"
        wrong = {"VIRTAX_API_KEY": "not-a-key-" + secrets.token_hex(8)}
        self.refused("wrong key", "plan", env=wrong)
        self.refused("wrong key on apply", "apply", "-auto-approve", env=wrong)
        self.refused("unreachable API", "plan", env={"VIRTAX_API": "https://virtax-check.invalid"})
        # The shrink of step "growth" completes this claim.

        self.step = "failed create"
        extra = self.work / "extra.tf"
        head = f'resource "virtax_disk" "extra" {{\n  resource_key = "extra"\n  name         = "extra"\n'
        extra.write_text(head + '  image        = "virtax-check.invalid/none:none"\n}\n', encoding="utf-8")
        self.create_badly("failed-create-tracked", interrupt=False)
        self.step = "interrupted create"
        extra.write_text(head + f'  image        = "{SLOW_IMAGE}"\n}}\n', encoding="utf-8")
        self.create_badly("interrupted-create-tracked", interrupt=True)
        extra.unlink()
        self.require(self.plan(0) == {}, "the plan is not empty after the failed creates")

    def create_badly(self, claim, interrupt):
        before = self.inventory()
        argv = ("apply", "-auto-approve", "-target=virtax_disk.extra")
        in_time = True
        if interrupt:
            in_time = self.interrupted(before, *argv)
        else:
            self.run(self.cli, *argv, expected=1)
        after = self.added(before, "extra")
        new = after.keys() - before.keys()
        held = self.state().get("virtax_disk.extra")
        self.require(len(new) == 1, "expected one new disk on the server", new=sorted(new))
        self.require(held and {held["values"]["id"]} == new, "ORPHAN: the server has a disk that the state does not know", new=sorted(new))
        self.record("tracked", status=held["status"] or "complete")
        # Removing it takes a plan of its own that touches nothing else.
        self.tf("destroy", "-auto-approve", "-target=virtax_disk.extra")
        self.settle(before, "the disk of a failed create was not removed")
        if in_time:
            self.prove(claim)
        else:
            self.unproved(claim, "the create finished before it could be interrupted")

    def interrupted(self, before, *args):
        """Ctrl-C as soon as the server has the object."""
        argv = (self.cli, *args)
        group = {"creationflags": sp.CREATE_NEW_PROCESS_GROUP} if os.name == "nt" else {"start_new_session": True}
        with (self.private / "interrupted.txt").open("w", encoding="utf-8") as out:
            child = sp.Popen(argv, cwd=self.work, env=self.env, stdin=sp.DEVNULL, stdout=out, stderr=sp.STDOUT, **group)
            try:
                for _ in range(240):
                    if child.poll() is not None or self.inventory().keys() - before.keys():
                        break
                    time.sleep(0.25)
                if child.poll() is None:
                    os.kill(child.pid, signal.CTRL_BREAK_EVENT) if os.name == "nt" else os.killpg(child.pid, signal.SIGINT)
                child.wait(timeout=300)
            except sp.TimeoutExpired:
                raise Failed("the interrupted apply did not stop. It may still run") from None
        self.record("interrupted apply", code=child.returncode)
        return child.returncode != 0

    def drift(self):
        self.step = "drift"
        network = self.output("network_id")
        want = self.inventory()[network]
        self.run("vx", "network", "update", network, "--name", "external-change", timeout=VX_TIMEOUT)
        self.require(self.inventory()[network]["name"] == "external-change", "vx did not rename the network")
        self.require(self.plan(2) == {"virtax_network.private": ["update"]}, "drift was not planned as one update")
        self.tf("apply", "private/check.tfplan")
        self.require(self.inventory()[network] == want, "the server does not show the repaired network")
        self.require(self.plan(0) == {}, "the plan is not empty after the repair")
        self.prove("drift-repaired", network=network)

    def imports(self):
        self.step = "import"
        before, state = self.inventory(), self.state()
        path = self.work / "main.tf"
        original = path.read_text(encoding="utf-8")
        self.save("ids.json", {address: r["values"]["id"] for address, r in state.items()})
        # The dangerous case first: the original configuration still names the origin.
        for address in ("virtax_machine.fork", "virtax_disk.scratch"):
            self.reimport(address, state)
            self.refused(f"import of {address} with its original configuration", "plan", says="mported " + address.split(".")[0][7:])
        body = original
        for line in ORIGINS.values():
            self.require(body.count(line) == 1, "the example changed, update ORIGINS")
            body = body.replace(line, "")
        path.write_text(body, encoding="utf-8")
        for address in state:
            if address not in ("virtax_machine.fork", "virtax_disk.scratch"):
                self.reimport(address, state)
            self.record("imported", address=address, id=state[address]["values"]["id"])
        self.require(self.plan(0) == {}, "the plan is not empty after the imports")
        after = self.state()
        self.require({a: r["values"]["id"] for a, r in after.items()} == {a: r["values"]["id"] for a, r in state.items()},
                     "the imported IDs differ")
        self.same(before, self.inventory(), "importing changed the server")
        self.prove("import-is-safe", objects=len(after))

    def reimport(self, address, state):
        self.tf("state", "rm", address)
        self.tf("import", address, state[address]["values"]["id"])

    def growth(self):
        self.step = "growth"
        disk = self.output("scratch_id")
        self.require(self.inventory()[disk]["size"] == GIB, "unexpected starting size")
        self.env["TF_VAR_extra_bytes"] = str(2 * GIB)
        self.require(self.plan(2) == {"virtax_disk.scratch": ["update"]}, "growth was not planned as one update")
        self.tf("apply", "private/check.tfplan")
        self.require(self.inventory()[disk]["size"] == 2 * GIB, "the server does not report the larger size")
        self.require(self.plan(0) == {}, "the plan is not empty after growing")
        self.prove("growth", disk=disk, size=2 * GIB)
        self.refused("shrink", "apply", "-auto-approve", f"-var=extra_bytes={GIB}", says="Disk shrink rejected")
        self.require(self.inventory()[disk]["size"] == 2 * GIB, "the disk changed size")
        self.prove("shrink-refused")
        self.prove("state-survives-failures")

    def settle(self, want, message):
        for left in reversed(range(CLEANUP_TRIES)):
            now_ = self.inventory()
            if now_ == want:
                return
            if left:
                time.sleep(POLL)
        self.same(want, now_, message)

    def cleanup(self):
        self.step = "cleanup"
        self.tf("destroy", "-auto-approve")
        self.require(self.state() == {}, "the state is not empty after destroy")
        # An empty state only says that the CLI knows of nothing. Ask the server.
        self.settle(self.baseline, "the server differs from before the run")
        self.prove("cleanup", objects=len(self.baseline), sha256=digest(self.baseline))
        if self.claims.get("external-preserved") is not False:
            self.prove("external-preserved", kinds=sorted({o["kind"] for o in self.baseline.values()}))

    def search_key(self):
        """Raw bytes of every file. Redaction covers our own records, this also covers what the CLI wrote."""
        found = [str(p.relative_to(self.work)) for p in self.work.rglob("*") if p.is_file() and self.key.encode() in p.read_bytes()]
        self.require(not found, "the API key is in a file. Revoke it", files=found)
        self.prove("no-credential-written")

    def leftovers(self):
        """What is on the server and was not before. Reported, never removed."""
        if not self.live or self.baseline is None:
            return None
        try:
            extra = {i: o for i, o in self.inventory().items() if i not in self.baseline}
        except Exception as error:  # the original failure matters more than this one
            self.record("leftovers unknown: the server could not be asked", error=type(error).__name__)
            return "unknown"
        out = []
        for name, o in sorted(extra.items(), key=lambda x: x[1]["kind"]):
            mine = o.get("labels", {}).get("stack_id") == self.stack or name in self.made
            out.append({"id": name, "kind": o["kind"], "origin": "this run" if mine else "UNKNOWN: not removed, ask its owner"})
        self.record("leftovers", objects=out)
        return out

    def execute(self):
        error, code = None, 0
        try:
            self.prepare()
            if self.live:
                for step in (self.fork, self.failures, self.drift, self.imports, self.growth, self.cleanup):
                    step()
        except (Failed, KeyboardInterrupt) as stop:
            error = str(stop) or "interrupted"
        except Exception as bug:  # what it says may hold server text, so only its kind is public
            (self.private / "error.txt").write_text(self.redact(f"{type(bug).__name__}: {bug}"), encoding="utf-8")
            error = f"{type(bug).__name__}, see private/error.txt"
        failed_at, self.step = self.step, "summary"
        if self.live:  # after a failure too
            try:
                self.search_key()
            except Failed as leak:
                error = f"{error}. {leak}" if error else str(leak)
        left = self.leftovers()
        unproved = sorted(c for c in CLAIMS if not self.claims.get(c)) if self.live else []
        if error:
            code, status = 1, "FAILED"
        elif unproved:
            code, status = 3, "INCOMPLETE"
        else:
            status = "PASSED" if self.live else "OFFLINE CHECKS PASSED, NO CLUSTER CONTACTED"
        summary = {"status": status, "finished": now(), "stack": self.stack, "live": self.live, "failed_at": failed_at if error else None,
                   "error": error, "claims": {c: bool(self.claims.get(c)) for c in CLAIMS} if self.live else None,
                   "unproved": unproved, "leftovers": left}
        (self.report / "summary.json").write_text(self.redact(json.dumps(summary, indent=1)) + "\n", encoding="utf-8")
        self.record(status, error=error, failed_at=summary["failed_at"], unproved=unproved)
        if error and self.live:
            print("Nothing was removed automatically. Follow \"After a failure\" in docs/demo.md with", self.work, file=sys.stderr)
        return code


def compare(work):
    """Read only: what is on the server now and was not before the run in work."""
    run = Run.__new__(Run)
    run.live, run.work, run.stack, run.step, run.commands = True, Path(work).resolve(), Path(work).resolve().name, "compare", 900
    run.report, run.private = run.work / "report", run.work / "private"
    run.key, run.env = os.environ.get("VIRTAX_API_KEY", ""), dict(os.environ)
    run.baseline = json.loads((run.private / "baseline.json").read_text(encoding="utf-8"))
    made = run.private / "made.json"
    run.made = json.loads(made.read_text(encoding="utf-8")) if made.exists() else {}
    lost = run.difference(run.baseline, run.inventory())
    left = run.leftovers()
    if lost["removed"] or lost["changed"]:
        run.record("EXTERNAL OBJECTS DIFFER", removed=lost["removed"], changed=lost["changed"])
        return 1
    return 1 if left else 0


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--authorized-live", action="store_true", help="make and destroy real resources on an authorized, dedicated cluster")
    parser.add_argument("--cli", choices=("tofu", "terraform"), default="tofu")
    parser.add_argument("--provider-binary", type=Path, help="test this released binary instead of building one")
    parser.add_argument("--platform", help="provider platform, such as linux_amd64 (default: this host)")
    parser.add_argument("--without-sentinel", action="append", default=[], choices=KINDS, metavar="KIND",
                        help="go on without an external object of this kind. The run then ends INCOMPLETE")
    parser.add_argument("--tunnel", action="store_true", help="VIRTAX_API is 127.0.0.1 or ::1, where your own SSH tunnel to a control node listens")
    parser.add_argument("--compare", metavar="DIR", help="read only: list what a run left behind, given its working directory")
    args = parser.parse_args(argv)
    if args.authorized_live or args.compare:
        if not (api_allowed(os.getenv("VIRTAX_API", ""), args.tunnel) and os.getenv("VIRTAX_API_KEY")):
            parser.error("this needs VIRTAX_API_KEY and VIRTAX_API=https://NAME, or 127.0.0.1 with --tunnel")
        if not shutil.which("vx"):
            parser.error("install vx v0.1.21 first. It exists for Linux and macOS")
    os.umask(0o077)
    if args.compare:
        return compare(args.compare)
    run = Run(args)
    print("Working directory:", run.work, flush=True)
    return run.execute()


if __name__ == "__main__":
    sys.exit(main())
