"""What docs/resources.md promises and scripts/verify.py does not touch, on the real cluster.

Usage, on the server in the repository copy: live-features.py CLI PROVIDER
Addresses and the private network, growth of a running machine, a memory step that Virtax cannot take, and a new revision of a Point.
"""
import argparse, re, sys, time
from pathlib import Path

sys.path.insert(0, "scripts")
import verify

MIB = 1 << 20


def main(cli, provider):
    run = verify.Run(argparse.Namespace(authorized_live=True, cli=cli, provider_binary=Path(provider), platform=None, without_sentinel=[], tunnel=True))
    print("Working directory:", run.work, flush=True)
    config = Path("examples/fork/main.tf").read_text()
    line = "  memory_bytes = 1073741824\n"
    run.require(config.count(line) == 1, "the example changed")
    run.prepare()
    path = run.work / "main.tf"
    path.write_text(config.replace(line, line + "  max_memory_bytes = 2147483648\n"))

    run.step = "addresses"
    run.tf("apply", "-auto-approve")
    run.added(run.baseline, "example")
    source, fork, point = run.output("source_id"), run.output("fork_id"), run.output("point_id")
    values = {a: r["values"] for a, r in run.state().items()}
    process, _ = run.process(source)
    for machine, name in ((source, "source"), (fork, "fork")):
        address = values["virtax_machine." + name]["address"]
        run.process(machine)
        shown = run.guest(machine, "ip", "-4", "-o", "addr", "show", "eth0").stdout
        run.require(address in shown, f"the {name} does not have the address the provider reports", address=address, guest=shown.strip())
        run.record(f"PASS: the guest of the {name} has the address in state", address=address)
    peer = values["virtax_machine.source"]["address"]
    run.redis(source, "SET", "who", "source")
    done = run.guest(fork, "redis-cli", "--raw", "-h", peer, "GET", "who")
    run.record("fork asks the source over the private network", code=done.returncode, answer=(done.stdout + done.stderr).strip()[:120])

    run.step = "growth of a running machine"
    before = run.inventory()
    text = path.read_text()
    grown = text.replace("  cpus         = 1\n", "  cpus         = 2\n").replace(line, f"  memory_bytes = {1536 * MIB}\n").replace('"redis-source"\n', '"redis-grown"\n  labels = { tier = "check" }\n')
    path.write_text(grown)
    run.require(run.plan(2) == {"virtax_machine.source": ["update"]}, "expected one update in place")
    run.tf("apply", "private/check.tfplan")
    begun, after = time.monotonic(), run.inventory()
    while True:  # Virtax agrees to the new shape, and the guest brings the processor up by itself a moment later
        cpus = run.guest(source, "nproc").stdout.strip()
        memory = int(re.search(r"MemTotal:\s+(\d+)", run.guest(source, "cat", "/proc/meminfo").stdout)[1]) // 1024
        waited = round(time.monotonic() - begun, 1)
        if cpus == "2" and memory > 1200 or waited > 30:
            break
        time.sleep(0.2)
    run.record("the guest sees", cpus=cpus, memory_mib=memory, seconds_after_apply=waited)
    run.require(cpus == "2" and memory > 1200, "the guest did not get the processors or the memory")
    run.require(run.process(source)[0] == process, "the process did not survive the growth")
    run.require(after[source]["name"] == "redis-grown" and after[source]["labels"]["tier"] == "check", "name or labels were not changed")
    run.require(before.keys() == after.keys() and run.plan(0) == {}, "the growth made or removed something, or the plan is not empty")
    run.record("PASS: 2 processors and 1.5 GiB, new name and label, same ID and same process")
    path.write_text(grown.replace(str(1536 * MIB), str(1536 * MIB + 1)))
    run.refused("memory between two steps", "plan")
    run.record("PASS: a value between two steps is refused at plan")
    path.write_text(grown)

    run.step = "new revision"
    run.redis(source, "SET", "generation", "second")
    run.env["TF_VAR_revision"] = "2"
    changes = run.plan(2)
    run.require(set(changes) == {"virtax_point.warm", "virtax_disk.clone", "virtax_machine.fork"} and all(set(a) == {"delete", "create"} for a in changes.values()),
                "expected the Point, its copy and the fork to be replaced, and nothing else")
    run.tf("apply", "private/check.tfplan")
    fork2 = run.output("fork_id")
    run.require(fork2 != fork and run.output("source_id") == source, "wrong machine replaced")
    run.require(run.process(fork2)[0] == process and run.redis(fork2, "GET", "generation") == "second", "the new fork does not come from the new Point")
    now = run.inventory()
    run.require(point not in now and fork not in now and len(now) == len(before), "the first generation was not removed", difference=run.difference(before, now))
    run.require(run.guest(fork2, "nproc").stdout.strip() == "2", "the fork did not inherit the grown shape")
    run.require(run.plan(0) == {}, "the plan is not empty after the new revision")
    run.record("PASS: a new Point, copy and fork with the present memory, the first generation gone, the source untouched")
    run.cleanup()
    run.search_key()
    print("LIVE FEATURES PASSED", cli, flush=True)


if __name__ == "__main__":
    try:
        main(*sys.argv[1:])
    except verify.Failed as why:
        print("LIVE FEATURES FAILED:", why, flush=True)
        sys.exit(1)
