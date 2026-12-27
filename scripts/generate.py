"""Run with protoc 33.5 and the pinned Go plugins in PATH."""
from pathlib import Path
import subprocess as sp

commit = "defc4b89c7bf02fb8206424f1e828d8444fabe9f"
root = Path(".tools/upstream")
if not root.exists():
    root.parent.mkdir(exist_ok=True)
    sp.run(["git", "clone", "--depth=1", "--branch=v0.1.21",
            "https://github.com/boxd-sh/virtax.git", str(root)], check=True)
def git(*args):
    return sp.check_output(["git", "-C", str(root), *args]).decode().strip()

if git("rev-parse", "HEAD") != commit or git("status", "--porcelain"):
    raise SystemExit("Need a clean Virtax checkout at " + commit)

files = {}
for package, names in [
    ("machine", "machine model"),
    ("cluster", "cluster ingress access storage changes nodes"),
    ("control", "network disk machine point"),
]:
    for name in names.split():
        target = "control/" + name if package == "control" else package
        files[f"virtax/{package}/{name}.proto"] = "virtax-declarative/internal/proto/" + target

include = ["-I" + str(root / directory / "proto") for directory in ("machine", "cluster", "control/api")]
# Only the public control services get client stubs. nodes.proto is read for its
# typed NoLeader and OutcomeUnknown answers, its node-to-node service is not used.
for plugin, wanted in (("go", files), ("go-grpc", [f for f in files if "/control/" in f])):
    cmd = ["protoc", *include, f"--{plugin}_out=.", f"--{plugin}_opt=module=virtax-declarative"]
    cmd += [f"--{plugin}_opt=M{k}={v}" for k, v in files.items()]
    sp.run([*cmd, *wanted], check=True)
