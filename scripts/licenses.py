"""Collect notices for the modules linked into the current build target."""
from pathlib import Path
import subprocess as sp

def go(*args):
    return sp.check_output(["go", *args], text=True).strip()

fmt = "{{if .Module}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}"
modules = sorted(set(go("list", "-deps", "-f", fmt, ".").splitlines()))
items = []
for row in modules:
    if not row or row.startswith("virtax-declarative "):
        continue
    module, version, directory = row.split(" ", 2)
    items.append((module + " " + version, Path(directory)))
items.append(("Go " + go("env", "GOVERSION"), Path(go("env", "GOROOT"))))
texts = {}
for label, root in items:
    files = sorted(p for p in root.iterdir() if p.name in {"LICENSE", "LICENSE.md", "LICENSE.txt", "NOTICE"})
    if not files:
        raise RuntimeError("Review license for " + label)
    for path in files:
        text = path.read_text(encoding="utf-8").strip()
        texts.setdefault(text, []).append(label + " / " + path.name)
with open("THIRD_PARTY.txt", "w", encoding="utf-8", newline="\n") as out:
    for i, (text, labels) in enumerate(texts.items()):
        if i:
            out.write("\n")
        out.write("\n".join(labels) + "\n" + "=" * 72 + "\n" + text + "\n")
