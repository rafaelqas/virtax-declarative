"""Build the release archives in the layout both registries expect. Publishes nothing.

Writes dist/: one zip per platform, terraform-provider-virtax_VERSION_manifest.json and
_SHA256SUMS. The same commit and Go version give the same bytes. Registries also want a
detached signature, which only the owner of the key can make:

    gpg --detach-sign dist/terraform-provider-virtax_VERSION_SHA256SUMS
"""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess as sp
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PLATFORMS = ["windows/amd64", "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"]
NAME = "terraform-provider-virtax"


def version():
    return re.search(r'resp\.Version = "([\d.]+)"', (ROOT / "internal/provider/provider.go").read_text(encoding="utf-8"))[1]


def main():
    number, dist = version(), ROOT / "dist"
    dist.mkdir(exist_ok=True)
    for old in dist.glob(NAME + "_*"):
        old.unlink()
    sums, inner = {}, {}
    for platform in PLATFORMS:
        goos, arch = platform.split("/")
        binary = dist / f"{NAME}_v{number}{'.exe' if goos == 'windows' else ''}"
        env = {**os.environ, "GOOS": goos, "GOARCH": arch, "CGO_ENABLED": "0", "GOFLAGS": "-mod=readonly"}
        sp.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", binary, "."], cwd=ROOT, env=env, check=True)
        raw = binary.read_bytes()
        binary.unlink()
        inner[platform] = hashlib.sha256(raw).hexdigest()
        path = dist / f"{NAME}_{number}_{goos}_{arch}.zip"
        with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as out:
            files = {binary.name: raw, **{n: (ROOT / n).read_bytes() for n in ("LICENSE", "NOTICE", "THIRD_PARTY.txt")}}
            for name, data in files.items():
                info = zipfile.ZipInfo(name)  # its fixed 1980 date keeps the archive reproducible
                info.create_system, info.compress_type = 3, zipfile.ZIP_DEFLATED
                info.external_attr = (0o755 if name == binary.name else 0o644) << 16
                out.writestr(info, data)
        sums[path.name] = hashlib.sha256(path.read_bytes()).hexdigest()
    manifest = dist / f"{NAME}_{number}_manifest.json"
    manifest.write_bytes((ROOT / "terraform-registry-manifest.json").read_bytes())
    sums[manifest.name] = hashlib.sha256(manifest.read_bytes()).hexdigest()
    text = "".join(f"{value}  {name}\n" for name, value in sorted(sums.items()))
    (dist / f"{NAME}_{number}_SHA256SUMS").write_text(text, encoding="utf-8", newline="\n")
    print(text + json.dumps({"binaries": inner}, indent=1))


if __name__ == "__main__":
    main()
