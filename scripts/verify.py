"""Build a private OpenTofu mirror. No cluster access unless --authorized-live is set."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess as sp
import time

ROOT = Path(__file__).resolve().parents[1]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--authorized-live", action="store_true",
                    help="create and destroy real resources on an authorized, isolated cluster")
parser.add_argument("--external-disk", help="existing disk ID to check before and after, read only")
args = parser.parse_args()
live = args.authorized_live
if live:
    if not (os.getenv("VIRTAX_API", "").startswith("https://") and os.getenv("VIRTAX_API_KEY")):
        parser.error("live checks require VIRTAX_API over TLS and VIRTAX_API_KEY")
    if not shutil.which("vx"):
        parser.error("install vx v0.1.21 first")
elif args.external_disk:
    parser.error("--external-disk requires live mode")

os.umask(0o077)
stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
stack = ("live-" if live else "offline-") + stamp.lower() + "-" + secrets.token_hex(4)
work = ROOT / "evidence" / stack
work.mkdir(parents=True)
print("Private working directory:", work, flush=True)
report = work / "checks.jsonl"
env = {k: v for k, v in os.environ.items() if not k.upper().startswith(("TF_", "TOFU_", "VIRTAX_"))}
env.update(TF_VAR_stack_id=stack, TF_INPUT="0", CHECKPOINT_DISABLE="1", TF_CLI_ARGS="-no-color")
env["VIRTAX_API"] = os.environ["VIRTAX_API"] if live else "127.0.0.1"
if live:
    env["VIRTAX_API_KEY"] = os.environ["VIRTAX_API_KEY"]

def record(step, **fields):
    row = dict(at=datetime.now(timezone.utc).isoformat(), stack=stack, live=live, step=step, **fields)
    print(step, fields, flush=True)
    with report.open("a", encoding="utf-8") as f:
        f.write(json.dumps(row) + "\n")

def require(condition, message):
    if not condition:
        raise SystemExit(message + ". Inspect the private working directory before retrying.")

def run(*argv, expected=0, check=True):
    # Do not persist CLI output. Only record the command, status and allowlisted evidence.
    proc = sp.run(argv, cwd=work, env=env, stdin=sp.DEVNULL, stdout=sp.PIPE,
                  stderr=sp.PIPE, encoding="utf-8", errors="replace", timeout=1200)
    record(" ".join(argv), code=proc.returncode)
    if check:
        require(proc.returncode == expected, "Unexpected CLI exit")
    return proc

def tofu(*args, **kwargs):
    return run("tofu", *args, **kwargs).stdout.strip()

def plan(code):
    tofu("plan", "-detailed-exitcode", "-out=check.tfplan", expected=code)
    doc = json.loads(tofu("show", "-json", "check.tfplan"))
    changes = {r["address"]: r["change"]["actions"] for r in doc.get("resource_changes", [])
               if r["change"]["actions"] != ["no-op"]}
    record("plan actions", changes=changes)
    return changes

def redis(machine, *command):
    return run("vx", "machine", "exec", machine, "--timeout", "10s", "--", "redis-cli", "--raw", *command, check=False)

def run_id(machine):
    for _ in range(30):
        p = redis(machine, "INFO", "server")
        if p.returncode == 0:
            for line in p.stdout.splitlines():
                if line.startswith("run_id:") and len(line) > 7:
                    return line[7:].strip()
        time.sleep(1)
    raise SystemExit("Redis did not become ready. State retained.")

def main():
    shutil.copyfile(ROOT / "examples/fork/main.tf", work / "main.tf")
    platform = sp.check_output(["go", "env", "GOOS", "GOARCH"], cwd=ROOT, text=True).split()
    mirror = work / "mirror"
    binary = mirror / "registry.terraform.io/virtax-declarative/virtax/0.1.0" / "_".join(platform) / (
        "terraform-provider-virtax_v0.1.0" + (".exe" if platform[0] == "windows" else ""))
    binary.parent.mkdir(parents=True)
    sp.run(["go", "build", "-trimpath", "-o", binary, "."], cwd=ROOT, check=True)
    record("provider binary", sha256=hashlib.sha256(binary.read_bytes()).hexdigest())
    rc = work / "local.rc"
    rc.write_text('provider_installation {\n filesystem_mirror {\n path = ' +
                  json.dumps(mirror.as_posix()) + '\n }\n}\n', encoding="utf-8")
    env["TF_CLI_CONFIG_FILE"] = str(rc)
    record("tofu version", version=tofu("version").splitlines()[0])
    tofu("init")
    tofu("validate")
    schemas = json.loads(tofu("providers", "schema", "-json"))["provider_schemas"]
    resources = next(iter(schemas.values()))["resource_schemas"]
    require(len(resources) == 4, "Expected four resource schemas")
    actions = plan(2)
    require(len(actions) == 7 and all(a == ["create"] for a in actions.values()), "Unexpected initial plan")
    if not live:
        record("offline validation complete")
        return
    release = json.loads(run("vx", "version", "--json").stdout)
    require(release["release"].lstrip("v") == "0.1.21", "Expected vx 0.1.21")
    record("vx version", release=release["release"], commit=release["commit"])
    if args.external_disk:
        run("vx", "disk", "get", args.external_disk)

    tofu("apply", "-auto-approve", "-target=virtax_machine.source")
    source = tofu("output", "-raw", "source_id")
    before = run_id(source)
    marker = redis(source, "SET", "continuity", stack)
    require(marker.returncode == 0 and marker.stdout.strip() == "OK", "Cannot seed Redis")
    tofu("apply", "-auto-approve")
    fork = tofu("output", "-raw", "fork_id")
    require(source != fork and run_id(fork) == before, "Redis process identity changed")
    result = redis(fork, "GET", "continuity")
    require(result.returncode == 0 and result.stdout.strip() == stack, "Missing in-memory value")
    record("same Redis run_id and marker", source=source, fork=fork,
           point=tofu("output", "-raw", "point_id"), run_id_sha256=hashlib.sha256(before.encode()).hexdigest())
    plan(0)
    network = tofu("output", "-raw", "network_id")
    run("vx", "network", "update", network, "--name", "external-change")
    require(plan(2) == {"virtax_network.private": ["update"]}, "Unexpected drift")
    tofu("apply", "check.tfplan")
    record("import target", network=network)
    tofu("state", "rm", "virtax_network.private")
    tofu("import", "virtax_network.private", network)
    plan(0)
    env["TF_VAR_extra_bytes"] = "2147483648"
    require(plan(2) == {"virtax_disk.scratch": ["update"]}, "Unexpected growth plan")
    tofu("apply", "check.tfplan")
    plan(0)
    shrink = run("tofu", "plan", "-var=extra_bytes=1073741824", expected=1)
    require("Disk shrink rejected" in shrink.stdout + shrink.stderr, "Wrong rejection")
    tofu("destroy", "-auto-approve")
    require(not tofu("state", "list"), "Residual state")
    if args.external_disk:
        run("vx", "disk", "get", args.external_disk)
    record("live validation complete")

if __name__ == "__main__":
    main()
