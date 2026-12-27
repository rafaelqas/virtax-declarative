"""Stop scripts/verify.py at a chosen point against the local double, then clean up with docs/demo.md.

Usage, inside what scripts/linux_prepare.sh packs: check.py CLI POINT
It first plans a destroy with the configuration in place, to show where that is refused.
"""
import json, os, pathlib, subprocess as sp, sys

W = pathlib.Path("/tmp/w")
cli, point = sys.argv[1:]
faults = {"ReadyAfter": 1, "FailImages": "none", "Key": "kkkk", "RestartFork": point == "fork"}
server = sp.Popen([str(W / "bin/double"), "127.0.0.1", json.dumps(faults)], stdout=sp.PIPE, text=True)
os.environ.update(DOUBLE_SIDE=server.stdout.readline().strip(), VIRTAX_API="127.0.0.1", VIRTAX_API_KEY="kkkk")
sys.path.insert(0, str(W / "scripts"))
import verify
verify.OUTPUT = pathlib.Path(os.environ["TMPDIR"]) / "evidence"
sys.stdout = open(os.devnull, "w")
Run, count = verify.Run, [0]
reimport, prove, tf = Run.reimport, Run.prove, Run.tf


def stop(where):
    raise verify.Failed("stopped for this test: " + where)


def reimported(run, address, state):
    reimport(run, address, state)
    count[0] += 1
    if count[0] == {"import-first": 1, "import-middle": 4}.get(point):
        stop(point)


def proved(run, claim, **fields):
    prove(run, claim, **fields)
    if (point, claim) in (("growth", "shrink-refused"), ("missing", "no-change")):
        stop(point)


def command(run, *args, **kwargs):
    if point == "failed-create" and args[0] == "destroy" and "-target=virtax_disk.extra" in args:
        stop(point)
    return tf(run, *args, **kwargs)


Run.reimport, Run.prove, Run.tf = reimported, proved, command
code = verify.main(["--authorized-live", "--tunnel", "--cli", cli, "--provider-binary", str(W / "provider")])
sys.stdout = sys.__stdout__
work = next(verify.OUTPUT.iterdir())
summary = json.loads((work / "report/summary.json").read_text())
print(f"{cli} {point}: verify exit {code}, {len(summary['leftovers'])} leftovers")
missing = ""
if point == "missing":  # as if the CLI had been killed before it wrote the state
    fork = json.loads(sp.check_output([cli, "output", "-json"], cwd=work, env={**os.environ, "TF_CLI_CONFIG_FILE": str(work / "local.rc"), "TF_VAR_stack_id": work.name}))["fork_id"]["value"]
    missing = f"$CLI state rm virtax_machine.fork >/dev/null\n$CLI import -no-color virtax_machine.fork {fork} | grep -c 'Import successful' | sed 's/^/imported /'\n"
script = f'''CLI={cli}
export TF_CLI_CONFIG_FILE="$PWD/local.rc" TF_VAR_stack_id="$(basename "$PWD")"
{missing}echo "tracked $($CLI state list | wc -l)"
$CLI plan -no-color -destroy >plain.txt 2>&1; echo "destroy with the configuration in place: plan exit $?" $(grep -o "Error: .*" plain.txt | sort -u)
mv main.tf main.tf.before && sed '/^resource /,$d' main.tf.before > main.tf && rm -f extra.tf
$CLI plan -no-color -destroy | grep "^Plan:"
for try in 1 2 3; do
  $CLI destroy -no-color -auto-approve >out.txt 2>&1; code=$?
  echo "destroy $try exit $code" $(grep -o "Error: .*" out.txt | sort -u)
  [ $code -ne 0 ] || break
done
echo "tracked $($CLI state list | wc -l)"
python3 {W}/scripts/verify.py --tunnel --compare "$PWD" >/dev/null; echo "compare exit $?"
'''
print(sp.run(["sh", "-c", script], cwd=work, capture_output=True, text=True).stdout)
server.kill()
