"""Faults the local double can only imitate, against the real cluster. Run on the server, in the repository copy.

Usage: live-faults.py CLI PROVIDER     (VIRTAX_API=127.0.0.1 and VIRTAX_API_KEY set, vx on PATH, passwordless sudo)

1. An answer lost on the wire after the server made the object, with the way back open and then closed.
2. The CLI and the provider killed with SIGKILL during a create.
3. The control plane down during a plan and an apply, and the control and worker services restarted under running machines.
Everything made is removed, and the inventory has to equal the one before.
"""
import argparse, os, re, signal, socket, subprocess as sp, sys, threading, time
from pathlib import Path

sys.path.insert(0, "scripts")
import verify
from verify import Failed

ADDRESS = {"private": "virtax_network.private", "base": "virtax_disk.base", "source": "virtax_machine.source"}


class Wire:
    """A forward from [::1]:7400 to 127.0.0.1:7400 that can hold answers back, cut, and stay closed."""
    def __init__(self):
        self.hold, self.closed, self.dropped, self.pairs = False, False, 0, []
        self.server = socket.create_server(("::1", 7400), family=socket.AF_INET6)
        threading.Thread(target=self.accept, daemon=True).start()

    def accept(self):
        while True:
            a, _ = self.server.accept()
            if self.closed:
                a.close()
                continue
            b = socket.create_connection(("127.0.0.1", 7400))
            self.pairs.append((a, b))
            threading.Thread(target=self.pump, args=(a, b, False), daemon=True).start()
            threading.Thread(target=self.pump, args=(b, a, True), daemon=True).start()

    def pump(self, src, dst, answers):
        try:
            while data := src.recv(65536):
                if answers and self.hold:
                    time.sleep(1.5)
                    if self.cutting:
                        self.dropped += len(data)
                        break
                dst.sendall(data)
        except OSError:
            pass
        for s in (src, dst):
            try:
                s.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass

    cutting = False

    def cut(self, stay_closed):
        self.cutting, self.closed = True, stay_closed
        time.sleep(1.6)  # what was held back is dropped now
        for pair in self.pairs:
            for s in pair:
                try:
                    s.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass
        self.pairs, self.hold, self.cutting = [], False, False


def new(run, before):
    return [i for i in run.inventory() if i not in before]


def apply_and(run, address, env, when):
    """Start an apply, call when() as soon as the server has a new object of that kind, and wait."""
    before, kind = run.inventory(), address.split(".")[0][7:]
    log = run.private / f"fault-{time.time():.0f}.txt"
    with log.open("w") as out:
        child = sp.Popen([run.cli, "apply", "-auto-approve", "-target=" + address], cwd=run.work, env={**run.env, **env},
                         stdin=sp.DEVNULL, stdout=out, stderr=sp.STDOUT, start_new_session=True)
        while child.poll() is None and not any(run.inventory()[i]["kind"] == kind for i in new(run, before) if i in run.inventory()):
            time.sleep(0.05)
        early = child.poll() is None
        when(child)
        code = child.wait(timeout=400)
    text = " ".join(re.sub(r"[│╷╵]", " ", log.read_text()).split())
    run.require(early, "the apply was over before the fault")
    return code, text, new(run, before)


def main(cli, provider):
    run = verify.Run(argparse.Namespace(authorized_live=True, cli=cli, provider_binary=Path(provider), platform=None, without_sentinel=[], tunnel=True))
    print("Working directory:", run.work, flush=True)
    run.prepare()
    wire, slow = Wire(), {"VIRTAX_API": "::1"}

    run.step = "answer lost, way back open"
    wire.hold = True
    code, text, made = apply_and(run, ADDRESS["private"], slow, lambda _: wire.cut(False))
    held = run.state().get(ADDRESS["private"], {})
    run.require(wire.dropped > 0, "no answer was dropped, so nothing was tested")
    run.require(code == 0 and len(made) == 1 and held["values"]["id"] == made[0] and not held["status"], "the lost answer was not reconciled", code=code, made=made)
    run.record("PASS: one object, found again by its labels and kept in state", dropped_bytes=wire.dropped, id=made[0])
    run.tf("destroy", "-auto-approve")
    run.settle(run.baseline, "the network was not removed")

    run.step = "answer lost, API gone"
    wire.hold, wire.dropped = True, 0
    code, text, made = apply_and(run, ADDRESS["private"], slow, lambda _: wire.cut(True))
    run.require(wire.dropped > 0 and code == 1 and "outcome unknown for creation_id" in text, "expected outcome unknown", code=code)
    run.require(len(made) == 1 and run.state() == {}, "expected one object on the server and none in state", made=made)
    run.record("PASS: reported as unknown, no retry was sent", id=made[0])
    wire.closed = False
    done = run.run(run.cli, "apply", "-auto-approve", "-target=" + ADDRESS["private"], expected=1)
    text = " ".join(re.sub(r"[│╷╵]", " ", done.stdout + done.stderr).split())
    run.require("resource_key already present" in text and made[0] in text and len(new(run, run.baseline)) == 1, "a second apply did not name the object, or made another")
    run.record("PASS: the next apply names the object and makes no second one")
    run.tf("import", ADDRESS["private"], made[0])
    run.record("PASS: imported by the ID in the message")

    run.step = "SIGKILL during a create"
    def kill(child):
        os.killpg(child.pid, signal.SIGKILL)
        sp.run(["pkill", "-9", "-f", str(run.private / "mirror")])
    code, _, made = apply_and(run, ADDRESS["source"], {}, kill)
    known = {r["values"]["id"] for r in run.state().values()}
    lost = [i for i in made if i not in known]
    run.record("killed", code=code, made=len(made), lost_from_state=lost)
    run.require(len(lost) >= 1, "nothing was lost from the state, so nothing was tested")
    for _ in range(3):
        done = run.run(run.cli, "apply", "-auto-approve", check=False)
        if done.returncode == 0:
            break
        text = " ".join(re.sub(r"[│╷╵]", " ", done.stdout + done.stderr).split())
        run.require("resource_key already present" in text, "the next apply failed for another reason")
        for i in re.findall(r"already present in this stack: (\w+)", text):
            run.require(i in lost, "the message names an object this kill did not lose", id=i)
            key = run.vx({"dsk": "disk", "mch": "machine", "net": "network"}[i[:3]], "get", i)["labels"]["resource_key"]
            run.tf("import", ADDRESS[key], i)
            run.record("imported after the kill", address=ADDRESS[key], id=i)
            if key == "base":  # docs/resources.md, Import: Virtax does not report a disk's source, so leave it out
                config = run.work / "main.tf"
                config.write_text(config.read_text().replace(verify.ORIGINS["virtax_disk.base"], ""))
    run.require(done.returncode == 0 and run.plan(0) == {}, "the plan is not empty after the recovery")
    keys = [o["labels"]["resource_key"] for i, o in run.inventory().items() if o.get("labels", {}).get("stack_id") == run.stack]
    run.require(sorted(keys) == sorted(set(keys)) and len(keys) == 7, "expected seven objects, each once", keys=keys)
    run.record("PASS: seven objects, each once, and an empty plan")
    for i, o in run.inventory().items():
        if i not in run.baseline:
            run.made[i] = {"kind": o["kind"], "role": "example"}

    run.step = "services restart"
    source, fork = run.output("source_id"), run.output("fork_id")
    ids, processes = {a: r["values"]["id"] for a, r in run.state().items()}, [run.process(m)[0] for m in (source, fork)]
    def service(verb, *names):
        sp.run(["sudo", "systemctl", verb, *("virtax-" + n for n in names)], check=True)
    service("stop", "control")
    state = run.state()
    for argv in (("plan",), ("apply", "-auto-approve", f"-var=extra_bytes={2 * verify.GIB}")):
        run.run(run.cli, *argv, expected=1)
        run.require(run.state() == state, "the state changed while the control plane was down")
    service("start", "control")
    for _ in range(60):
        if run.run("vx", "--json", "node", "list", check=False).returncode == 0:
            break
        time.sleep(1)
    run.require(run.plan(0) == {}, "the plan is not empty after the control plane came back")
    run.record("PASS: control plane down: refused, state kept, then an empty plan")
    service("restart", "control")
    run.require(run.run(run.cli, "plan", "-detailed-exitcode", check=False).returncode == 0, "a plan right after a restart of the control plane failed")
    run.record("PASS: a plan started right after a control restart is empty")
    service("restart", "worker")
    time.sleep(5)
    run.require([run.process(m)[0] for m in (source, fork)] == processes, "a process did not survive the worker's restart")
    run.require(run.plan(0) == {} and {a: r["values"]["id"] for a, r in run.state().items()} == ids, "the worker's restart changed the plan or an ID")
    run.record("PASS: worker restarted: same processes, same IDs, empty plan")
    run.cleanup()
    run.search_key()
    print("LIVE FAULTS PASSED", cli, flush=True)


if __name__ == "__main__":
    try:
        main(*sys.argv[1:])
    except Failed as why:
        print("LIVE FAULTS FAILED:", why, flush=True)
        sys.exit(1)
