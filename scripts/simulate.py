"""Rehearse scripts/verify.py --authorized-live against the local double. No cluster, no credentials.

Usage: python scripts/simulate.py SCENARIO [--host 127.0.0.1|::1] [--cli tofu|terraform] [--provider-binary FILE]
       python scripts/simulate.py --all [--cli tofu|terraform] [--log DIR]

Every scenario but the first two breaks one promise. verify.py has to notice each of them, for
the right reason. The exit status here says whether it did.
The provider only dials port 7400 on loopback, so --all runs one lane per address.
Only the TLS gate, waiting times and the output directory differ from a live run.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import queue
import subprocess as sp
import sys
import tempfile
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
KEY = "simulated-key-4b1d"
# name: (faults, {claim: call to make once it is proved}, environment, options, exit status, words of the failure)
SCENARIOS = {
    "healthy": ({}, {}, {}, [], 0, ""),
    "transient-errors": ({"FailGets": 3, "NoLeader": 2, "BusyDisk": 1}, {}, {}, [], 0, ""),
    "restarted-fork": ({"RestartFork": True}, {}, {}, [], 1, "the fork runs another process"),
    "shared-memory": ({"ShareForkMemory": True}, {}, {}, [], 1, "share memory"),
    "shared-disk": ({"ShareForkDisk": True}, {}, {}, [], 1, "share a disk"),
    "dead-source": ({"StopSourceOnFork": True}, {}, {}, [], 1, "the source stopped answering"),
    "restarted-source": ({"RestartSource": True}, {}, {}, [], 1, "source process was restarted"),
    "planning-writes": ({}, {"source-continues": ("fault", {"StrayOnRead": True})}, {}, [], 1, "planning changed the server"),
    "growth-not-kept": ({"KeepSize": True}, {}, {}, [], 1, "apply private/check.tfplan exited 1"),
    "leaked-disks": ({}, {"shrink-refused": ("fault", {"LeakDisks": True})}, {}, [], 1, "differs from before the run"),
    "damaged-sentinel": ({}, {"shrink-refused": ("damage", None)}, {}, [], 1, "differs from before the run"),
    "stranger": ({}, {"shrink-refused": ("stranger", None)}, {}, [], 1, "differs from before the run"),
    "hung-client": ({}, {}, {"DOUBLE_HANG": "1"}, [], 1, "did not finish in"),
    "read-only-proc": ({}, {}, {"DOUBLE_READ_ONLY_PROC": "1"}, [], 3, ""),
    "missing-sentinel": ({}, {}, {}, ["--without-sentinel", "machine"], 3, ""),
}


def tools(folder):
    exe = ".exe" if os.name == "nt" else ""
    for tool in ("double", "vx"):
        sp.run(["go", "build", "-o", str(folder / (tool + exe)), "./internal/double/cmd/" + tool], cwd=ROOT, check=True)
    return folder


def simulate(name, host, cli, binary, folder):
    faults, triggers, environment, options, *_ = SCENARIOS[name]
    folder = Path(folder) if folder else tools(Path(tempfile.mkdtemp(prefix="virtax-tools-")))
    os.environ.update(environment)
    server = sp.Popen([str(folder / "double"), host, json.dumps({"ReadyAfter": 1, "FailImages": "none", "Key": KEY, **faults})],
                      stdout=sp.PIPE, text=True)
    side = server.stdout.readline().strip()

    def call(path, body=None):
        return urllib.request.urlopen(f"http://{side}/{path}", json.dumps(body).encode()).read()

    os.environ.update(PATH=str(folder) + os.pathsep + os.environ["PATH"], DOUBLE_SIDE=side, VIRTAX_API=host, VIRTAX_API_KEY=KEY)
    sys.path.insert(0, str(ROOT / "scripts"))
    import verify
    verify.api_allowed = lambda api: api == host
    verify.OUTPUT = Path(tempfile.mkdtemp(prefix="virtax-simulated-"))
    verify.POLL, verify.CLEANUP_TRIES, verify.VX_TIMEOUT = 0.5, 4, 10
    prove = verify.Run.prove

    def proved(run, claim, **fields):
        first = claim not in run.claims
        prove(run, claim, **fields)
        if first and claim in triggers:
            call(*triggers[claim])
    verify.Run.prove = proved
    try:
        code = verify.main(["--authorized-live", "--cli", cli, *options, *(["--provider-binary", binary] if binary else [])])
    finally:
        server.kill()
    summary = json.loads(next(verify.OUTPUT.glob("*/report/summary.json")).read_text(encoding="utf-8"))
    want, words = SCENARIOS[name][4:]
    good = code == want and words in (summary["error"] or "")
    sys.stderr.flush()
    print(json.dumps({"scenario": name, "cli": cli, "exit": code, "as_expected": good,
                      **{k: summary[k] for k in ("status", "failed_at", "error", "unproved", "leftovers")}}), flush=True)
    return 0 if good else 1


def everything(cli, binary, log):
    folder = tools(Path(tempfile.mkdtemp(prefix="virtax-tools-")))
    if not binary:
        binary = str(folder / ("provider" + (".exe" if os.name == "nt" else "")))
        sp.run(["go", "build", "-trimpath", "-o", binary, "."], cwd=ROOT, check=True)
    hosts = queue.Queue()
    for host in ("127.0.0.1", "::1"):
        hosts.put(host)

    def one(name):
        host = hosts.get()
        try:
            done = sp.run([sys.executable, __file__, name, "--host", host, "--cli", cli, "--provider-binary", binary, "--tools", str(folder)],
                          capture_output=True, text=True, encoding="utf-8")
        finally:
            hosts.put(host)
        if log:
            text = done.stdout + done.stderr
            for private in (tempfile.gettempdir(), str(Path.home())):
                for form in (private, private.replace("\\", "/"), json.dumps(private)[1:-1]):
                    text = text.replace(form, "%LOCAL%")
            Path(log).mkdir(parents=True, exist_ok=True)
            (Path(log) / f"{cli}-{name}.log").write_text(text, encoding="utf-8", newline="\n")
        last = json.loads(done.stdout.strip().splitlines()[-1]) if done.returncode == 0 else {}
        print("ok  " if last else "BAD ", name, last.get("exit"), last.get("status"), last.get("error") or "", flush=True)
        return bool(last)
    with ThreadPoolExecutor(2) as pool:
        return 0 if all(list(pool.map(one, SCENARIOS))) else 1


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("scenario", nargs="?", choices=SCENARIOS)
    parser.add_argument("--all", action="store_true")
    parser.add_argument("--host", default="127.0.0.1", choices=("127.0.0.1", "::1"))
    parser.add_argument("--cli", default="tofu", choices=("tofu", "terraform"))
    parser.add_argument("--provider-binary")
    parser.add_argument("--tools", help=argparse.SUPPRESS)
    parser.add_argument("--log", help="with --all, write one log per scenario here")
    a = parser.parse_args()
    if a.all == bool(a.scenario):
        parser.error("give a scenario or --all")
    sys.exit(everything(a.cli, a.provider_binary, a.log) if a.all else simulate(a.scenario, a.host, a.cli, a.provider_binary, a.tools))
