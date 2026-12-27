"""Run the live branch of scripts/verify.py, unmodified on disk, against the local audit double.

Usage: python audit/livesim/run.py SCENARIO [127.0.0.1|::1] [--proposed]

Only two things are replaced in memory: the API gate (https -> loopback) and the output directory.
Every other line of verify.py runs as written. --proposed also inserts the checks in proposed.py. No cluster, no credentials, no network beyond loopback.
"""
import json
import os
from pathlib import Path
import subprocess as sp
import sys
import tempfile
import threading
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
SCENARIOS = {
    "healthy": {},
    # Must be caught: the fork boots afresh instead of resuming.
    "restarted-fork": {"RestartFork": True},
    # Each of these breaks one promise that the live check is meant to prove.
    "shared-memory": {"ShareForkMemory": True},
    "leaked-disks": {"LeakDisks": True},
    "dead-source": {"StopSourceOnFork": True},
    "damaged-sentinel": {},
    # A transient poll error during the first apply: what does the operator get?
    "transient-error": {"ReadyAfter": 1, "FailGets": 1},
}
proposed = "--proposed" in sys.argv
if proposed:
    sys.argv.remove("--proposed")
name = sys.argv[1]
host = sys.argv[2] if len(sys.argv) > 2 else "127.0.0.1"
tmp = Path(tempfile.mkdtemp(prefix="virtax-livesim-"))
exe = ".exe" if os.name == "nt" else ""
for tool in ("double", "vx"):
    sp.run(["go", "build", "-tags", "audit", "-o", str(tmp / (tool + exe)), "./audit/cmd/" + tool], cwd=ROOT, check=True)
faults = {"ReadyAfter": 1, **SCENARIOS[name]}
server = sp.Popen([str(tmp / ("double" + exe)), host, json.dumps(faults)], stdout=sp.PIPE, text=True)
side = server.stdout.readline().strip()

def dump():
    return json.load(urllib.request.urlopen(f"http://{side}/dump"))

source = (ROOT / "scripts/verify.py").read_text(encoding="utf-8")
def swap(old, new):
    global source
    assert source.count(old) == 1, old
    source = source.replace(old, new)
swap('os.getenv("VIRTAX_API", "").startswith("https://") and os.getenv("VIRTAX_API_KEY")', "True")
swap('work = ROOT / "evidence" / stack', f"work = Path({str(tmp)!r}) / stack")
if proposed:
    from proposed import CHECKS
    for anchor, code in CHECKS:
        swap(anchor, code.lstrip("\n") + anchor)
    swap("CLEANUP_TRIES = 30", "CLEANUP_TRIES = 2")

os.environ.update(PATH=str(tmp) + os.pathsep + os.environ["PATH"], AUDIT_SIDE=side, VIRTAX_API=host, VIRTAX_API_KEY="local-double")
if name == "damaged-sentinel":
    def damage():
        while not any(m["name"] == "redis-fork" for m in dump()["machines"].values()):
            time.sleep(0.2)
        urllib.request.urlopen(f"http://{side}/damage-external")
    threading.Thread(target=damage, daemon=True).start()
sys.argv = ["verify.py", "--authorized-live", "--external-disk", "external"]
verdict = "PASS"
try:
    exec(compile(source, "verify.py", "exec"), {"__name__": "__main__", "__file__": str(ROOT / "scripts/verify.py")})
except SystemExit as stop:
    verdict = f"FAIL: {stop.code}"
finally:
    after = dump()
    server.kill()
left = {k: sorted(after[k]) for k in ("networks", "disks", "machines", "points") if after[k]}
print(json.dumps({"scenario": name, "proposed checks": proposed, "verify.py": verdict, "left on server": left, "sentinel": {
    k: after["disks"].get("external", {}).get(k) for k in ("name", "size")}}))
