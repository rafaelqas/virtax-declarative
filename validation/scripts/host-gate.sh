#!/usr/bin/env bash
# Read-only look at a host: is it fit for Virtax 0.1.21 with a 64 GiB pool? Usage: host-gate.sh before|after
set -uo pipefail
stage=${1:?before or after the headers}
bad=0
ok()   { echo "PASS  $*"; }
no()   { echo "FAIL  $*"; bad=1; }
is()   { local what=$1; shift; if "$@" >/dev/null 2>&1; then ok "$what"; else no "$what"; fi; }
rel=$(uname -r)
echo "# $(date -u +%FT%TZ) stage=$stage"
. /etc/os-release; echo "os      $PRETTY_NAME $(uname -m)"
echo "kernel  $rel"
echo "cpu     $(nproc) x $(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2-)"
echo "memory  $(free -b | awk '/Mem:/{printf "%.1f GiB total, %.1f GiB available", $2/2^30, $7/2^30}')"
echo "glibc   $(ldd --version | head -1)"
is "kernel is 6.17 or later" bash -c "[ \"\$(printf '6.17\n%s\n' '$rel' | sort -V | head -1)\" = 6.17 ]"
is "systemd is running" test -d /run/systemd/system
is "sudo without a password" sudo -n true
is "/dev/kvm is a device" test -c /dev/kvm
is "KVM opens and answers API version 12" sudo python3 -c 'import fcntl,os,sys; f=os.open("/dev/kvm",os.O_RDWR); sys.exit(fcntl.ioctl(f,0xAE00)!=12)'
is "KVM makes a VM and a vCPU" sudo python3 -c 'import fcntl,os; f=os.open("/dev/kvm",os.O_RDWR); vm=fcntl.ioctl(f,0xAE01,0); fcntl.ioctl(vm,0xAE41,0)'
is "the kernel loads modules" test -e /proc/modules
is "modules are not disabled" bash -c '[ "$(cat /proc/sys/kernel/modules_disabled)" = 0 ]'
sudo mkdir -p /var/lib/virtax
free=$(df -B1 --output=avail /var/lib/virtax | tail -1); size=$(df -B1 --output=size /var/lib/virtax | tail -1)
keep=$(( size/50 > 20*2**30 ? size/50 : 20*2**30 ))
left=$(( 64*2**30 - $(sudo stat -c '%b*%B' /var/lib/virtax/pool.img 2>/dev/null || echo 0) ))
awk -v f=$free -v s=$size -v k=$keep -v l=$left 'BEGIN{g=2^30; printf "disk    %.2f GiB size, %.2f free, %.2f still to be written by a full pool, %.2f kept: %.2f to spare\n", s/g, f/g, l/g, k/g, (f-k-l)/g}'
is "room for a full 64 GiB pool and the reserve" test $((free-keep-left)) -ge 0
df -hT /var/lib/virtax | sed 's/^/        /'
echo "route   $(ip route get 1.1.1.1 | head -1)"
ip -br -4 addr | sed 's/^/addr    /'
is "HTTPS to the release bucket" curl -fsSI -m 15 https://storage.googleapis.com/virtax-releases/releases/0.1.21/manifest.json
is "HTTPS to Docker Hub" bash -c '[ "$(curl -s -m 15 -o /dev/null -w "%{http_code}" https://registry-1.docker.io/v2/)" = 401 ]'
for p in 80 443 7400 7401 7402 7480; do ss -Htln "sport = :$p" | grep -q . && echo "note    port $p is taken: $(sudo ss -Htlnp "sport = :$p" | head -1)"; done
if [ "$stage" = after ]; then
  b=/lib/modules/$rel/build
  is "headers are where DKMS looks" test -e $b/Makefile
  is "headers are for this very kernel" bash -c "[ \"\$(make -s -C $b kernelrelease)\" = '$rel' ]"
  echo "source  $(apt-cache policy linux-headers-$rel | tr -s ' \n' ' ')"
  echo "dkms    $(dkms --version)"
  echo "kernel compiler  $(sed 's/.*(\(.*gcc[^)]*\)).*/\1/' /proc/version | cut -c1-90)"
  echo "host compiler    $(gcc --version | head -1)"
  c=$b/include/config/auto.conf
  for o in MODULES KVM MAPPING_DIRTY_HELPERS VHOST_NET VHOST_VSOCK DUMMY GENEVE TUN NF_TABLES MODVERSIONS MODULE_SIG_FORCE; do
    echo "config  CONFIG_$o=$(grep -m1 "^CONFIG_$o=" $c | cut -d= -f2)"
  done
fi
exit $bad
