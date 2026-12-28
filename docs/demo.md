# Live check and demo

`scripts/verify.py --authorized-live` makes a source and a fork on a real cluster, checks every claim against the server through the official `vx`, and removes what it made. It passed on a real single-node Virtax v0.1.21 cluster on 27 December 2026, with OpenTofu and with Terraform: see the [live validation report](../validation/LIVE-VALIDATION.md).

Go through the [operator checklist](operator-checklist.md) first. The cluster has to be dedicated: the check compares the whole inventory before and after, so anything another user does makes it fail.

## Rehearse

```sh
python3 scripts/verify.py                 # init, validate and plan. No server
python3 scripts/simulate.py --all         # the whole procedure against the local double
```

## Run

From the repository root, with `vx` v0.1.21 on PATH and trace logging off:

```sh
export VIRTAX_API=https://api.example.com
read -rs VIRTAX_API_KEY && export VIRTAX_API_KEY
python3 scripts/verify.py --authorized-live --cli tofu --provider-binary /path/to/terraform-provider-virtax_v0.1.1
```

Through an SSH tunnel use `VIRTAX_API=127.0.0.1` and add `--tunnel`. `vx` follows the leader's own address when it can reach it, and that connection is cleartext. Run it from a computer that reaches port 7400 only through the tunnel.

The key needs to list, create, change and remove networks, disks, machines and Points, and to run commands in machines.

| Exit | Meaning |
|---|---|
| 0 PASSED | Every claim was proved. |
| 1 FAILED | A check did not hold. Nothing was removed after that point. |
| 2 | Wrong options or environment. Nothing was contacted. |
| 3 INCOMPLETE | It finished, but a claim could not be proved. `unproved` names it. Do not present it as a pass. |

| Step | What it proves |
|---|---|
| look around | The inventory holds still, and there is an external network, disk, machine and Point to watch over. |
| fork | The fork has the same Redis `run_id`, the value in memory and the file on disk, and its own machine, disk and address. |
| isolation | Values written on both sides afterwards stay on their side, in memory and on disk with the page cache emptied. The source is still the same process. |
| state survives failures | A wrong key and an unreachable API change neither state nor server. |
| failed, interrupted create | A disk from an image that does not exist, and a create stopped with Ctrl-C, stay in state and can be removed. The second needs an image that the worker has not fetched before. If it is done too soon, the run ends INCOMPLETE. |
| drift | A rename through `vx` is planned as one update, and the server shows the repair. |
| import | A fork and a disk whose configuration still names their origin are refused, not replaced. Then all seven objects are imported with an empty plan. |
| growth | The server reports 2 GiB under the same ID. A shrink is refused. |
| cleanup | The server holds exactly what it held before, frozen disks without labels included. |

Around every plan the inventory is compared too.

`report/` in the printed directory can be shared after you read it: it has times, statuses, object IDs and a hash of the `run_id`, and no CLI output. `private/` has state, plans, inventories and raw output. Never share it.

## After a failure

The check stops and removes nothing. Machines may still be running and using the budget. The steps are the same for OpenTofu and Terraform. Use the CLI that made the state. The `cli` line of `report/checks.jsonl` names it.

1. Read `report/summary.json`. `failed_at` and `error` say what happened. `leftovers` lists what is on the server and was not before.
2. Go to the printed directory and restore the environment. The stack is the directory's name.

   ```sh
   cd evidence/live-...
   export CLI=tofu           # or terraform
   export TF_CLI_CONFIG_FILE="$PWD/local.rc" TF_VAR_stack_id="$(basename "$PWD")"
   export VIRTAX_API=https://api.example.com
   read -rs VIRTAX_API_KEY && export VIRTAX_API_KEY
   cp terraform.tfstate private/terraform.tfstate.before-recovery
   ```

3. Compare `$CLI state list` with `leftovers`. Import an object of this run that is missing from the state, with `$CLI import ADDRESS ID`, before the next step. The seven addresses are the resources in `main.tf`. Frozen disks never appear in the state. They belong to the Point.
4. Take the resources out of the configuration. The state still has them. Otherwise the CLI plans the configuration first and may refuse to go on, with “Refusing to replace an imported …”, “Disk shrink rejected” or “Disk origin removed”.

   ```sh
   mv main.tf main.tf.before && sed '/^resource /,$d' main.tf.before > main.tf && rm -f extra.tf
   ```

5. Review `$CLI plan -destroy`. It must only destroy, and only what step 3 listed. Then run `$CLI destroy`. If it says that a disk or network is still in use, run it again: the state of an imported object does not record what depends on it, so the order can be wrong once.
6. Ask the server. This reads only, and exits 0 when nothing is left and nothing else changed. Through a tunnel add `--tunnel`:

   ```sh
   python3 ../../scripts/verify.py --compare "$PWD"
   ```

7. Remove by hand what is still there, one ID at a time and in this order. First `vx machine get ID`, `vx point get ID`, `vx disk get ID` or `vx network get ID` has to show the label `stack_id` with this stack.

   ```sh
   vx machine stop ID --wait && vx machine remove ID
   vx point remove ID        # takes its frozen disks with it
   vx disk remove ID         # refused while a machine uses it or a Point holds it
   vx network remove ID      # refused while a machine has a net on it
   ```

   Then repeat step 6.

The commands up to step 6 were tested against the local double with both CLIs, at [six points of failure](../remediation/evidence/recovery/). On the real cluster all seven steps were run with both CLIs, at [seven points](../validation/evidence/07-recovery.txt), step 7 included.

**Never remove an object marked UNKNOWN because it appeared during the run.** Frozen disks have no labels. Match them to a Point first. Ask the owner about anything else.

Keep the directory until step 6 exits 0. Then finish with [Afterwards](operator-checklist.md#7-afterwards): the external objects, the key and the bill.

## Screen recording, 2 minutes 50 seconds

| Time | Picture and narration |
|---|---|
| 0–20 s | Show the HCL graph. “One state describes a private network, three disks, two machines and a Point.” |
| 20–45 s | Show the source apply and the Redis marker. “We are going to copy a running process. Here is a value written after boot.” |
| 45–80 s | Zoom in on `disks["boot"]` and the second machine. “Virtax freezes the boot disk with the Point. The fork uses its own writable copy.” |
| 80–110 s | Two machine IDs, one Redis `run_id`, one marker. Then write a different value on each side and read both. Show an empty second plan. |
| 110–140 s | Show the rename outside, one in-place change and the repair. Import the fork and show the refusal to replace it. |
| 140–170 s | Show the rejected shrink and the cleanup. End on the server's inventory, equal to the one before. |

The [recording of the real cluster](../validation/demo/live-demo.txt) follows this order (`asciinema play validation/demo/live-demo.cast`). If a variable raised `extra_bytes`, give it to destroy too, or the CLI plans a shrink first and refuses.

Use only observed live results. Label a rehearsal as simulated. Cut waiting time, keep the order visible and hide authentication.
