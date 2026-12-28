#!/usr/bin/env bash
# A reboot of the only host under a live stack. Two halves around "boxd machine reboot": live-reboot.sh before|after CLI PROVIDER
# (env.sh sourced, in the repository copy)
set -uo pipefail
half=$1 cli=$2 provider=$3; work=~/reboot; export TF_CLI_CONFIG_FILE=$work/local.rc TF_VAR_stack_id=reboot-check
ids() { $cli state pull | python3 -c 'import json,sys; print(sorted(i["attributes"]["id"] for r in json.load(sys.stdin)["resources"] for i in r["instances"]))'; }
phases() { vx --json machine list | python3 -c 'import json,sys; [print("  ", m["name"], m.get("phase"), "wanted", m.get("wanted")) for m in json.load(sys.stdin)["machines"]]'; }
if [ "$half" = before ]; then
  mkdir -p $work; cp examples/fork/main.tf $work; cd $work
  m=mirror/registry.terraform.io/virtax-declarative/virtax/0.1.1/linux_amd64; mkdir -p $m; cp "$provider" $m/
  printf 'provider_installation {\n filesystem_mirror {\n path = "%s/mirror"\n }\n}\n' "$work" > local.rc
  $cli init >/dev/null && $cli apply -no-color -auto-approve | grep "Apply complete"
  s=$($cli output -raw source_id); vx machine exec "$s" -- sh -c 'echo before-reboot > /var/lib/marker; sync'
  ids > ids.before; phases; sync
else
  cd $work; echo "up since $(uptime -s), kernel $(uname -r)"; grep -c '^virtax_host ' /proc/modules | sed 's/^/host module loaded: /'
  for s in control storage worker ingress; do echo "virtax-$s $(systemctl is-active virtax-$s)"; done
  phases
  $cli plan -no-color -detailed-exitcode > plan.txt 2>&1; echo "plan exit $? (0 is empty)"; grep -E "No changes|^Plan:|Warning|not running" plan.txt | sort | uniq -c
  [ "$(ids)" = "$(cat ids.before)" ] && echo "PASS the state has the same IDs" || echo "FAIL the IDs differ"
  for m in $($cli output -raw source_id) $($cli output -raw fork_id); do vx machine start "$m" --wait 2>&1 | grep -iE "error|running" | head -2; done
  sleep 3; phases
  vx machine exec "$($cli output -raw source_id)" -- cat /var/lib/marker
  $cli plan -no-color -detailed-exitcode >/dev/null 2>&1; echo "plan exit $? after the start"
  $cli destroy -no-color -auto-approve | grep "Destroy complete"
fi
