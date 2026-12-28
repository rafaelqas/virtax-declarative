#!/usr/bin/env bash
# Read-only look at an installed single-node cluster. VIRTAX_API and VIRTAX_API_KEY set, vx on PATH.
set -uo pipefail
rel=$(uname -r)
echo "# $(date -u +%FT%TZ)"
vx version
echo "--- host module"; dkms status; grep '^virtax_host ' /proc/modules
modinfo -k "$rel" virtax_host 2>/dev/null | grep -E '^(filename|vermagic|srcversion|version)'
ls -l /dev/virtax* 2>/dev/null
sudo dmesg | grep -E ' virtax_host' | tail -5
echo "--- services"; for s in control console storage worker ingress; do echo "virtax-$s $(systemctl is-active virtax-$s) restarts=$(systemctl show -p NRestarts --value virtax-$s)"; done
echo "--- nodes"; vx node list; echo "--- pool"; vx cluster pool
sudo stat -c 'pool.img %s bytes, %b blocks of %B written' /var/lib/virtax/pool.img
df -B1 --output=avail / | tail -1 | awk '{printf "free on / %.2f GiB\n", $1/2^30}'
