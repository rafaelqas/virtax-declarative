#!/usr/bin/env bash
# The external objects of docs/operator-checklist.md, section 4: "theirs", made by hand and never by the provider.
# Also proves that a guest writes to its disk and reads the same bytes back with an empty page cache.
# Usage: sentinels.sh make|remove DIRECTORY   (VIRTAX_API and VIRTAX_API_KEY set, vx on PATH)
set -euo pipefail
what=${1:?make or remove}; dir=${2:?directory}; mkdir -p "$dir"; ids=$dir/ids.env
id() { python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])'; }
say() { echo "$(date -u +%FT%TZ) $*"; }
lists() { for k in network disk machine point; do vx --json $k list > "$dir/$1-$k.json"; done; }
if [ "$what" = make ]; then
  lists empty
  net=$(vx --json network create --name theirs | id); echo "net=$net" > "$ids"; say "network $net"
  disk=$(vx --json disk from-image docker.io/library/busybox:1.37 --name theirs | id); echo "disk=$disk" >> "$ids"
  vx disk wait "$disk"; say "disk $disk ready"
  machine=$(vx --json machine create "$disk" --name theirs --cpus 1 --memory 512M -- sleep 1000000 | id); echo "machine=$machine" >> "$ids"
  vx machine wait "$machine" running; say "machine $machine running"
  vx machine exec "$machine" -- sh -c 'dd if=/dev/urandom of=/marker bs=1M count=64 2>/dev/null; sync; sha256sum /marker; echo 3 > /proc/sys/vm/drop_caches; sha256sum /marker' | tee "$dir/marker.txt"
  [ "$(cut -d' ' -f1 "$dir/marker.txt" | sort -u | wc -l)" = 1 ] && [ "$(wc -l < "$dir/marker.txt")" = 2 ] || { say "FAIL marker"; exit 1; }
  say "PASS 64 MiB written, read back from the disk with the same hash"
  point=$(vx --json machine capture "$machine" --name theirs | id); echo "point=$point" >> "$ids"
  vx point wait "$point"; say "point $point ready"
  lists made
else
  . "$ids"; lists before-removal
  vx machine exec "$machine" -- sha256sum /marker | cut -d' ' -f1 | grep -qx "$(head -1 "$dir/marker.txt" | cut -d' ' -f1)" && say "PASS the marker still has its hash"
  vx machine stop "$machine" --wait; vx machine remove "$machine"; say "machine removed"
  vx point remove "$point"; say "point removed"
  vx disk remove "$disk"; say "disk removed"
  vx network remove "$net"; say "network removed"
  sleep 20; lists after-removal
fi
