#!/bin/sh
# Make the archive that scripts/linux.sh runs, from any host with Go.
#
#   scripts/linux_prepare.sh DOWNLOADS OUTPUT.tar
#
# DOWNLOADS holds the official linux_amd64 builds: tofu, terraform and
# python.tgz (python-build-standalone, install_only, musl). The provider under
# test is the one from dist/, so run scripts/release.py first.
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/internal"
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
unzip -oqj dist/terraform-provider-virtax_*_linux_amd64.zip 'terraform-provider-virtax_v*' -d "$work"
mv "$work"/terraform-provider-virtax_v* "$work/provider"
go build -o "$work/bin/double" ./internal/double/cmd/double
go build -o "$work/bin/vx" ./internal/double/cmd/vx
for name in acceptance client resources; do
	go test -c -o "$work/$name.test" "./internal/$name"
done
cp "$1/tofu" "$1/terraform" "$work/bin/"
cp "$1/python.tgz" "$work/"
cp -r scripts examples "$work/"
cp -r internal/acceptance "$work/internal/"
tar cf "$2" -C "$work" .
sha256sum "$work/provider"
