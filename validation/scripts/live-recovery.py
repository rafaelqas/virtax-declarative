"""Stop scripts/verify.py at a chosen point against the real cluster, then recover with docs/demo.md, "After a failure".

Usage, in the repository copy on the server: live-recovery.py CLI PROVIDER POINT...
It is remediation/evidence/recovery/check.py without the double. "by-hand" follows step 7: vx alone removes everything.
"""
import json, os, subprocess as sp, sys, time
from pathlib import Path

ROOT = Path.cwd()
STOPS = {"fork": "continuity", "missing": "no-change", "by-hand": "no-change", "growth": "shrink-refused"}
IMPORTS = {"import-first": 1, "import-middle": 4}
BY_HAND = """
ids() { python3 -c 'import json,sys; [print(k) for k,v in json.load(open("private/made.json")).items() if v["kind"]==sys.argv[1]]' $1; }
alive() { vx --json $1 list | grep -c "\\"$2\\""; }
for m in $(ids machine); do vx --json machine get $m | grep -c "$TF_VAR_stack_id" >/dev/null && vx machine stop $m --wait >/dev/null && vx machine remove $m >/dev/null && echo "removed machine"; done
for p in $(ids point); do vx --json point get $p | grep -c "$TF_VAR_stack_id" >/dev/null && vx point remove $p >/dev/null && echo "removed point"; done
sleep 3
for d in $(ids disk); do [ "$(alive disk $d)" -gt 0 ] && vx --json disk get $d | grep -c "$TF_VAR_stack_id" >/dev/null && vx disk remove $d >/dev/null && echo "removed disk"; done
for n in $(ids network); do vx --json network get $n | grep -c "$TF_VAR_stack_id" >/dev/null && vx network remove $n >/dev/null && echo "removed network"; done
"""
DESTROY = """
echo "tracked $($CLI state list | wc -l)"
$CLI plan -no-color -destroy >private/plain.txt 2>&1; echo "destroy with the configuration in place: plan exit $?" $(grep -o "Error: .*" private/plain.txt | sort -u)
mv main.tf main.tf.before && sed '/^resource /,$d' main.tf.before > main.tf && rm -f extra.tf
$CLI plan -no-color -destroy | grep "^Plan:"
for try in 1 2 3; do
  $CLI destroy -no-color -auto-approve >private/out.txt 2>&1; code=$?
  echo "destroy $try exit $code" $(grep -o "Error: .*" private/out.txt | sort -u)
  [ $code -ne 0 ] || break
done
echo "tracked $($CLI state list | wc -l)"
"""


def child(cli, provider, point):
    sys.path.insert(0, str(ROOT / "scripts"))
    import verify
    Run, count = verify.Run, [0]
    reimport, prove, tf = Run.reimport, Run.prove, Run.tf

    def stop():
        raise verify.Failed("stopped for this test: " + point)

    def reimported(run, address, state):
        reimport(run, address, state)
        count[0] += 1
        if count[0] == IMPORTS.get(point):
            stop()

    def proved(run, claim, **fields):
        prove(run, claim, **fields)
        if STOPS.get(point) == claim:
            stop()

    def command(run, *args, **kwargs):
        if point == "failed-create" and args[0] == "destroy" and "-target=virtax_disk.extra" in args:
            stop()
        return tf(run, *args, **kwargs)

    Run.reimport, Run.prove, Run.tf = reimported, proved, command
    return verify.main(["--authorized-live", "--tunnel", "--cli", cli, "--provider-binary", provider])


def main():
    if sys.argv[1] == "child":
        sys.exit(child(*sys.argv[2:]))
    cli, provider, *points = sys.argv[1:]
    bad = 0
    for point in points:
        begun = time.time()
        done = sp.run([sys.executable, __file__, "child", cli, provider, point], capture_output=True, text=True)
        work = Path(next(l for l in done.stdout.splitlines() if l.startswith("Working directory:")).split(": ", 1)[1])
        summary = json.loads((work / "report/summary.json").read_text())
        print(f"{cli} {point}: verify exit {done.returncode}, {summary['error']}, {len(summary['leftovers'])} leftovers", flush=True)
        env = {**os.environ, "CLI": cli, "TF_CLI_CONFIG_FILE": str(work / "local.rc"), "TF_VAR_stack_id": work.name}
        before = ""
        if point == "missing":  # as if the CLI had been killed before it wrote the state
            fork = json.loads(sp.check_output([cli, "output", "-json"], cwd=work, env=env))["fork_id"]["value"]
            before = f"$CLI state rm virtax_machine.fork >/dev/null\n$CLI import -no-color virtax_machine.fork {fork} | grep -c 'Import successful' | sed 's/^/imported /'\n"
        script = (BY_HAND if point == "by-hand" else before + DESTROY)
        out = sp.run(["bash", "-c", script], cwd=work, env=env, capture_output=True, text=True)
        print(out.stdout + out.stderr, end="")
        for _ in range(12):  # a removed disk may need a moment
            code = sp.run([sys.executable, str(ROOT / "scripts/verify.py"), "--tunnel", "--compare", str(work)], env=env, capture_output=True).returncode
            if code == 0:
                break
            time.sleep(5)
        print(f"compare exit {code}; {time.time() - begun:.0f} s\n", flush=True)
        if code:
            bad = 1
            break  # never start another run over leftovers
    print("RECOVERY", "FAILED" if bad else "PASSED", cli)
    sys.exit(bad)


if __name__ == "__main__":
    main()
