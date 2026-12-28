# Local verification report

**0.1.1:** see the [remediation report](../remediation/REMEDIATION-REPORT.md). The [live validation report](../validation/LIVE-VALIDATION.md) has what was proved on real Virtax infrastructure on 27 December 2026.

What follows is the original report on the first build, kept as history. An independent audit then found defects that these checks had missed.

## First build, 0.1.0

26 December 2026 BRT · Windows amd64 · Go 1.27.5 · Virtax contracts v0.1.21 · provider code at 2e724a6.

| Check | Observed result |
|---|---|
| `python scripts/generate.py` and Git diff | No generated changes. 11 upstream proto files, 4 service bindings. |
| `go mod verify`, `go vet ./...`, `go build -trimpath` | Passed. Clean build cache tested. Windows amd64 executable and Linux amd64 cross-build. |
| `go test -count=1 -cover ./...` | Passed. 93.3% statement coverage in client, 41.7% in resources. CLI subprocess coverage excluded. |
| `python scripts/verify.py` | Offline init, validate, schema export, plan and JSON inspection passed. Seven creates, zero changes or destroys. |
| Development overrides | Both CLIs validated. OpenTofu planned seven creates with the expected local override warning. |
| OpenTofu 1.13.13 CLI test | Passed against the local gRPC double in 28.46 s. |
| Terraform 1.14.6 CLI test | Passed against the same double in 32.83 s. |

The CLI tests used real plugin processes and local state. Each initial plan sent zero mutation RPCs. Seven writes built the fixture. Repeated plan and apply added zero writes. The simulated external rename produced exit 2 and repair restored exit 0. Permission denial produced exit 1 and the next successful refresh converged. Network, source machine, Point and scratch disk imports each yielded an empty plan. Disk source removal and shrink were rejected. Growth from 1 to 2 GiB, CPU resize from 1 to 2, one explicit recapture and destruction passed. The unrelated disk survived. Unit doubles also exercised lost replies, a create deadline, ambiguous matches, marker changes and state preservation.

## Outstanding live evidence

No cluster has been provisioned or contacted. Real guest state continuity, Redis image startup, native async transitions, permission policy, remote TLS and service-side cleanup remain unverified. Linux was cross-compiled only. The demo image tag can change. Require authorized dedicated infrastructure, compatible Linux/KVM, storage, TLS endpoint and a scoped API key. Run the [live procedure](demo.md) only after authorization. No publication or registration was performed.
