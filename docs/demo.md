# Live check and three-minute demo

Run only on an authorized isolated Virtax v0.1.21 cluster with an approved resource budget. Verify Linux, KVM, kernel 6.17 or later, matching headers and DKMS where required, storage space, image pull access and working guest exec with the operator. See the [official installation guide](https://docs.virtax.dev/setup/install). This script never installs host software. Use an isolated cluster because this demo runs Redis with no configured password and no public ingress. A private network alone does not establish tenant isolation.

## Rehearsal

1. Install the matching `vx` client. Provide `VIRTAX_API` and `VIRTAX_API_KEY` through a secure session. Leave trace logging off. Use the Redis image from the example, preferably replacing the tag with a verified digest for the target architecture before recording.
2. Run `python scripts/verify.py --authorized-live` from the repository root. To check an existing unrelated disk, append `--external-disk` and its ID. Only Disk.Get is requested for this control object.
3. Keep the printed working directory private. Its `checks.jsonl` records UTC times, CLI statuses, selected IDs, plan actions, the provider hash and the hash of the matching Redis run identifier. The script deliberately omits raw CLI output. Check the final completion entry. Never publish state or saved plans.

The script creates a fresh local state and stack ID. A targeted first apply creates the source and its prerequisites so Redis can be seeded before capture. Guest exec uses `redis-cli --raw INFO server` and `SET continuity` with the public test marker. The full apply captures the Point and resumes the fork. Two different machine IDs must report the same Redis run_id and the same marker. No reboot or application restore is requested.

Next the script checks a zero-diff plan, renames the network through vx, checks that only the network changes, repairs it, removes just its state entry and imports it again. It doubles the scratch disk, verifies convergence, rejects the reverse change and destroys the managed stack. An optional external disk must still exist.

**On failure** the script stops and leaves the work directory intact. Real resources may still be running. Return to that directory, use its absolute `local.rc` as `TF_CLI_CONFIG_FILE`, restore `TF_VAR_stack_id` from the report and set `TF_VAR_extra_bytes=2147483648` if growth took place. Restore the same API environment. Compare `tofu state list` and Virtax labels. Follow [recovery](resources.md#ownership-import-and-uncertain-writes) for missing entries. Review `tofu plan -destroy` before cleanup with `tofu destroy`. A new script invocation uses a different stack.

## Screen recording, 2 minutes 50 seconds

| Time | Picture and narration |
|---|---|
| 0–20 s | Show the HCL graph. “One state describes a private network, three disks, two machines and a Point.” |
| 20–45 s | Show the source apply and the Redis marker. “We are going to copy a running process. Here is a value written after boot.” |
| 45–80 s | Zoom in on `disks["boot"]` and the second machine. “Virtax freezes the boot disk with the Point. The fork uses its own writable copy.” |
| 80–110 s | Compare the two live machine IDs, matching Redis run_id and marker. Show a second plan with zero changes. |
| 110–140 s | Show the external rename, one in-place change, repair, import and empty plan. |
| 140–170 s | Show the rejected shrink, graceful stop and cleanup. End on the empty state and the surviving external disk if supplied. |

Use only observed live results in the submission. Label any local rehearsal as simulated. Cut waiting time, keep operation order visible and hide authentication screens.
