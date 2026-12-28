# Live validation of 0.1.1

27 and 28 December 2026, UTC. Virtax 0.1.21 (`defc4b8`) on one Boxd server in Frankfurt with 16 vCPU and 32 GiB. Provider from commit `1b70bb2`, tag `v0.1.1-rc.1`. The [original report](../validation/LIVE-VALIDATION.md) is in Portuguese and says a little more about the host.

**It passed, and no provider code changed.** The binaries were the ones in [CHECKSUMS](../remediation/CHECKSUMS.txt): `827d77dd…` for Linux amd64 and `4d296865…` for Windows amd64.

| Check | OpenTofu 1.13.13 | Terraform 1.14.6 | Evidence |
|---|---|---|---|
| Whole live procedure, on the server | 16 of 16, 46 s | 16 of 16, 47 s | [reports](../validation/evidence/live/) |
| Whole live procedure, from Windows by SSH tunnel | 16 of 16, 6 min 21 s | not run | [report](../validation/evidence/live/live-20261228t000719z-ce1aeb3b-windows/report/summary.json) |
| Recovery after a stop at seven points | 7 of 7 | 7 of 7 | [log](../validation/evidence/07-recovery.txt) |
| Lost answers, SIGKILL, restarted services | 8 of 8 | 8 of 8 | [log](../validation/evidence/08-faults.jsonl) |
| Addresses, growth while running, new revision | 5 of 5 | 5 of 5 | [log](../validation/evidence/09-features.jsonl) |
| Server rebooted under a live stack | passed | not run | [log](../validation/evidence/10-reboot.txt) |

## What was seen

| Topic | Observation |
|---|---|
| Capture | A Point of a running machine was ready in about a second. |
| Continuity | The fork has another ID, disk and address, and the same Redis `run_id`, the value in memory and the file on disk. |
| Isolation | Later writes stay on their side, in memory and on disk with the page cache emptied. The source is still the same process. |
| Convergence | Every second plan was empty. No object was made twice, also when an answer was lost. |
| Drift | A network renamed with `vx` gave one update, and the server showed the repair. |
| Import | Seven objects imported with an empty plan. A configuration that would replace an imported machine or disk was refused. |
| Growth | 1 to 2 processors and 1 to 1.5 GiB on a running machine, same process. The guest had the processor 0.7 to 0.9 s after the apply. |
| Cleanup | Four external objects and the frozen disk of their Point had the same inventory hash from start to end. A 64 MiB file inside the external machine kept its hash. |

## Faults we caused

- **Answer lost, network back:** the object was found by its labels and went into state.
- **Answer lost, API gone:** reported as `outcome unknown`, with no retry. The next apply named the existing ID and made nothing. Import took it in.
- **SIGKILL to the CLI and the provider during creates:** with OpenTofu a disk and a machine were missing from state, with Terraform a machine. They were imported by the ID in the message. Seven objects, each once, and an empty plan.
- **Control plane down:** plan and apply failed and left state alone.
- **Worker restarted:** same processes, same IDs.
- **Server rebooted:** Virtax started the machines again. Same IDs and an empty plan. Memory does not survive a reboot, and the disk did.

## What it corrected

Nothing in the provider. In the guides: an API key cannot make another API key, `vx` has a Windows build, and a disk grown through a variable needs that variable at destroy.

The new test scripts failed a few times before they passed, each time through a mistake of their own. The objects they left were removed with the documented procedure and the inventory compared before the next try. All reports from the server are in [all-run-reports.tar.gz](../validation/evidence/all-run-reports.tar.gz), these included. There, `FAILED` with "stopped for this test" is the deliberate stop of the recovery tests.

## Cost and end state

The server lived for 43 minutes and cost US$0.06. Afterwards the account had no machine, disk or snapshot in any region.

## Limits

No remote API over TLS, one host with one worker, no arm64 or macOS run, no Virtax release after 0.1.21, no load or endurance test. Each procedure takes one to seven minutes.
