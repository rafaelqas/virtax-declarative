#!/usr/bin/env bash
# The story of docs/demo.md on the real cluster, for a recording. Run inside: script --log-out demo.txt --log-timing demo.tm
# Usage: demo.sh PROVIDER   (env.sh sourced, in the repository copy)
set -uo pipefail
provider=$1; stack=demo-$(date -u +%H%M%S); work=~/demo-$stack; mkdir -p "$work"; cp examples/fork/main.tf "$work"; cd "$work"
m=mirror/registry.terraform.io/virtax-declarative/virtax/0.1.1/linux_amd64; mkdir -p $m; cp "$provider" $m/
printf 'provider_installation {\n filesystem_mirror {\n path = "%s/mirror"\n }\n}\n' "$work" > local.rc
export TF_CLI_ARGS=-no-color TF_CLI_CONFIG_FILE=$work/local.rc TF_VAR_stack_id=$stack
say() { printf '\n\033[1;36m# %s\033[0m\n' "$*"; sleep 2; }
run() { printf '\033[1;32m$\033[0m %s\n' "$*"; sleep 0.7; bash -c "$*"; echo; sleep "${pause:-1.5}"; }
quiet='grep -vE "^(\s*$|.*(Refreshing state|Reading\.\.\.|Still creating))"'
redis() { echo "vx machine exec $1 -- redis-cli $2"; }
tofu init >/dev/null
lists() { for k in network disk machine point; do vx --json $k list | grep -oE '"id": "[a-z]+_[0-9a-f]+"'; done | sort; }
lists > before.txt
clear 2>/dev/null
say "Virtax Declarative 0.1.1 on a real Virtax 0.1.21 cluster"
run "vx version; vx node list"
run "grep -E '^resource|copy_from|point_id' main.tf"
say "Start a Redis machine and write a value into its memory"
run "tofu apply -auto-approve -target=virtax_machine.source 2>&1 | grep -E 'Creation complete|Apply complete'"
s=$(tofu output -raw source_id)
for _ in 1 2 3 4 5 6 7 8 9 10; do vx machine exec "$s" -- redis-cli ping 2>/dev/null | grep -q PONG && break; sleep 1; done
run "$(redis "$s" 'SET continuity written-after-boot')"
run "$(redis "$s" 'INFO server') | grep run_id"
say "Freeze the running machine in a Point, clone its disk, resume a fork"
run "tofu apply -auto-approve 2>&1 | grep -E 'Creation complete|Apply complete'"
f=$(tofu output -raw fork_id)
say "Another machine, the same process: equal run_id, and the value is there"
run "$(redis "$f" 'INFO server') | grep run_id"
run "$(redis "$f" 'GET continuity')"
say "From here on they are apart"
run "$(redis "$s" 'SET side source'); $(redis "$f" 'SET side fork')"
run "$(redis "$s" 'GET side'); $(redis "$f" 'GET side')"
say "Nothing left to do"
run "tofu plan 2>&1 | grep -E 'No changes|Plan:'"
say "Somebody renames the network outside. The plan sees it, apply repairs it"
n=$(tofu output -raw network_id)
run "vx network update $n --name external-change >/dev/null; tofu plan 2>&1 | grep -E '~ name|Plan:'"
run "tofu apply -auto-approve 2>&1 | grep 'Apply complete'; vx --json network get $n | grep '\"name\"'"
say "Import never replaces a running machine: the configuration names a Point that Virtax does not report"
run "tofu state rm virtax_machine.fork >/dev/null; tofu import virtax_machine.fork $f 2>&1 | grep successful; tofu plan 2>&1 | grep -A4 'Error:'"
sed -i.bak '/^  point_id  /d' main.tf
run "diff main.tf.bak main.tf; tofu plan 2>&1 | grep -E 'No changes|Plan:'"
say "A disk grows, and never shrinks"
run "tofu apply -auto-approve -var extra_bytes=2147483648 2>&1 | grep -E '~ size|Apply complete'"
run "tofu apply -auto-approve -var extra_bytes=1073741824 2>&1 | grep 'Error:'"
say "Remove it all, and ask the server, not the state"
run "tofu destroy -auto-approve -var extra_bytes=2147483648 2>&1 | grep -E 'Destroy complete|Error:'"
sleep 5; lists > after.txt
pause=3 run "vx machine list; vx point list; vx network list; vx disk list"
if cmp -s before.txt after.txt; then say "The server holds exactly the objects it held before ($(wc -l < after.txt) of somebody else's)"; else say "FAILED: the server differs from before"; exit 1; fi
