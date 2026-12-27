#!/bin/sh
# Run the CLI tests and the rehearsal of the live check on Linux, in parallel.
#
#   scripts/linux.sh PREPARED.tar LOG_DIR [test ...]
#
# Needs root for network namespaces: every lane gets a loopback of its own, so
# port 7400 is free in each and nothing can reach the outside. All files live
# in a tmpfs that goes away with this process. scripts/linux_prepare.sh makes
# PREPARED.tar.
set -eu
if [ "${LANE:-}" = "" ]; then
	exec env LANE=root unshare -m "$0" "$@"
fi
prepared=$1
mkdir -p "$2"
logs=$(cd "$2" && pwd)
shift 2
mount -t tmpfs -o size=6g tmpfs /tmp
mkdir /tmp/w
tar xf "$prepared" -C /tmp/w
cd /tmp/w
tar xzf python.tgz
chmod u+x provider ./*.test bin/*
export HOME=/tmp PATH="/tmp/w/bin:/tmp/w/python/bin:$PATH" CHECKPOINT_DISABLE=1

lane() { # name command...
	name=$1
	shift
	begin=$(date +%s)
	mkdir "/tmp/$name"
	code=0
	TMPDIR="/tmp/$name" unshare -n sh -c 'ip link set lo up && exec "$@"' lane "$@" >"/tmp/$name.log" 2>&1 || code=$?
	cp "/tmp/$name.log" "$logs/$name.log"
	echo "$name exit $code $(($(date +%s) - begin))s" | tee -a "$logs/exits.txt"
}

: >"$logs/exits.txt"
for unit in client resources; do
	lane "unit-$unit" "./$unit.test" -test.count=1 -test.v
done
tests=${*:-$(cd internal/acceptance && ../../acceptance.test -test.list . | grep ^Test) simulate}
jobs=0
for cli in tofu terraform; do
	for test in $tests; do
		if [ "$test" = simulate ]; then
			for scenario in $(python3 -c 'import sys; sys.path.insert(0, "scripts"); import simulate; print(*simulate.SCENARIOS)'); do
				lane "$cli-simulate-$scenario" python3 scripts/simulate.py "$scenario" --cli "$cli" --provider-binary "$PWD/provider" --tools "$PWD/bin" &
				jobs=$((jobs + 1))
				[ $((jobs % 8)) -ne 0 ] || wait
			done
		else
			(cd internal/acceptance && VIRTAX_TEST_CLI=$cli VIRTAX_TEST_PROVIDER=/tmp/w/provider lane "$cli-$test" /tmp/w/acceptance.test -test.count=1 -test.v -test.run "^$test\$") &
			jobs=$((jobs + 1))
			[ $((jobs % 8)) -ne 0 ] || wait
		fi
	done
done
wait
! grep -v ' exit 0 ' "$logs/exits.txt"
