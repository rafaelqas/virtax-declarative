# Virtax Declarative

**Fork a running machine from a Terraform file.** An OpenTofu and Terraform provider for [Virtax](https://github.com/boxd-sh/virtax) networks, disks, machines and Points, built to stay correct when a create goes wrong.

**[Watch the demo](https://github.com/rafaelqas/virtax-declarative/releases/download/v0.1.1-rc.1/virtax-declarative-demo.mp4)**: 2 min 56 s, with an uncut run on a real cluster, captions and no sound.

![One Redis process is frozen in a Point and goes on in two machines](media/fork.png)

A Point holds a machine's memory, processes and disk, taken while the machine runs. This provider makes Points and forks ordinary resources: you plan them, review them, repair drift and destroy them.

```hcl
resource "virtax_point" "warm" {
  resource_key = "warm"
  name         = "redis-warm"
  machine_id   = virtax_machine.source.id
}

resource "virtax_disk" "clone" {
  resource_key = "clone"
  name         = "redis-clone"
  copy_from    = virtax_point.warm.disks["boot"]
}

resource "virtax_machine" "fork" {
  resource_key = "fork"
  name         = "redis-fork"
  point_id     = virtax_point.warm.id
  disk_id      = virtax_disk.clone.id
  network_id   = virtax_network.private.id
}
```

The [full example](examples/fork/main.tf) starts Redis, freezes it and resumes it in a second machine. On a real cluster the fork answered with the same Redis `run_id`, a value Redis draws anew at every start. [Read the recording](validation/demo/live-demo.txt), or play it: `asciinema play validation/demo/live-demo.cast`.

## What was proved on a real cluster

One Virtax 0.1.21 server, 27 December 2026, with the binaries that `scripts/release.py` builds from the tag `v0.1.1-rc.1`. The [live validation report](docs/live-validation.md) has the evidence, the scripts and the cost.

| Check | OpenTofu 1.13.13 | Terraform 1.14.6 |
|---|---|---|
| The whole live procedure, 16 claims | 16 of 16 | 16 of 16 |
| The same from Windows through an SSH tunnel | 16 of 16 | not run |
| Recovery after a run stopped halfway, 7 points | 7 of 7 | 7 of 7 |
| Lost answers, SIGKILL, services restarted | 8 of 8 | 8 of 8 |
| Growth of a running machine, addresses, new Point revision | 5 of 5 | 5 of 5 |
| Whole server rebooted under a live stack | passed | not run |

**Not proved:** a remote API over TLS, more than one host, arm64 and macOS (compiled only), Virtax releases after 0.1.21, and long or heavy use.

## How it uses Virtax

![OpenTofu or Terraform, the provider and the Virtax cluster](media/architecture.png)

The provider calls the Virtax control API over gRPC, with Go clients generated from the Apache-2.0 protobuf files at a pinned commit. It never runs `vx`. The hard part is what the API leaves open, and what the provider does about it:

- **A create has no idempotency key.** Each object gets three labels: `stack_id`, `resource_key` and a random `creation_id`. When the answer to a create is lost, the provider looks for the labels for up to 30 seconds and adopts the object it finds. If it cannot know, it says so and stops. It never sends an uncertain create again, and the next apply names the object instead of making a second one.
- **A create can fail after Virtax accepted it.** The object stays in state, tainted, also after Ctrl-C. Nothing that exists is forgotten.
- **Virtax does not report what a running fork came from,** nor how a disk was made. After an import the provider refuses any plan that would replace the object, and lists the arguments that differ.
- **Missing is not the same as unreachable.** State forgets an object only when Virtax names that object as missing, twice in a row. A bare NotFound from a proxy keeps it.
- **A write is repeated only when Virtax says by type that it did not happen:** `NoLeader`, or `DiskNotLetGo` while a worker releases a disk.
- **Bad values are refused at plan,** before anything changes: memory between two 128 MiB steps, a smaller disk, a replacement that would need the same key twice.

![A create whose answer is lost is never sent again](media/uncertain-create.png)

This is not exactly-once. Two runs of one stack at the same time can still race. The [resource and recovery guide](docs/resources.md) has the exact rules.

## Run it

You need Go 1.27.5, Python 3.12 or later, and OpenTofu 1.13.13 or Terraform 1.14.6 on PATH.

### Without a cluster

```sh
go test ./...                       # unit tests
VIRTAX_TEST_CLI=tofu go test -v ./internal/acceptance   # 27 cases with the real CLI and a Virtax double
python scripts/verify.py            # init, validate and plan the example, contacts nothing
python scripts/simulate.py --all    # rehearse the live check, 15 scenarios
```

The rehearsal tests the test: two scenarios are healthy, and each of the others breaks one promise, such as memory shared between source and fork or a leaked disk. The live check has to notice every one. The double simulates the Virtax API in memory, and no machine runs. Leave port 7400 free on loopback. For Terraform set `VIRTAX_TEST_CLI=terraform` and add `--cli terraform` to the scripts.

### On a Virtax cluster

Use a dedicated Virtax 0.1.21 cluster. [One server is enough](https://docs.virtax.dev/setup/one-server). On the control node, or through a tunnel to it, on Linux:

```sh
python3 scripts/release.py          # builds dist/, the same bytes from the same commit
mkdir -p mirror/registry.terraform.io/virtax-declarative/virtax
cp dist/*_linux_amd64.zip mirror/registry.terraform.io/virtax-declarative/virtax/
cat > local.rc <<RC
provider_installation {
  filesystem_mirror { path = "$PWD/mirror" }
}
RC
export TF_CLI_CONFIG_FILE=$PWD/local.rc TF_VAR_stack_id=my-first-fork
export VIRTAX_API=127.0.0.1         # or https://api.example.com
read -rs VIRTAX_API_KEY && export VIRTAX_API_KEY
cd examples/fork && tofu init && tofu apply
```

Then compare the two machines, and clean up:

```sh
for m in $(tofu output -raw source_id) $(tofu output -raw fork_id); do vx machine exec $m -- redis-cli INFO server | grep run_id; done
tofu destroy
```

To repeat the whole validation, follow the [live procedure](docs/demo.md) and the [operator checklist](docs/operator-checklist.md).

**Connection.** A remote API must be `https://` with a DNS name, checked against the system's certificates. Cleartext is accepted only on `127.0.0.1` and `::1`, port 7400, for a tunnel: `ssh -N -L 127.0.0.1:7400:LISTEN_ADDRESS:7400 USER@CONTROL_NODE`. A private IP is refused on purpose, because the key would cross the network in cleartext. The key is read from the environment only and never reaches state or logs. State holds everything else, so protect it.

## What it does not do

It covers four resource types. Hosts, public ports, secrets, gateways and data sources are out of scope, and so are EFI starts, external egress and turning machines on and off. No registry has the provider yet, so it installs from the archives. [Virtax's own provider](https://github.com/boxd-sh/terraform-provider-virtaxinstall) installs clusters. This one works on a cluster that exists.

## What is new, and how it was made

Everything here was written during the Virtax holiday hackathon: the first commit is from 26 December 2026. Not ours are the Virtax protobuf files, from which `internal/proto` is generated, and the Go modules in [THIRD_PARTY.txt](THIRD_PARTY.txt).

It was built with AI coding agents under one person's direction. An AI audit of the first build found [21 defects](audit/AUDIT-REPORT.md), two of them blockers. The [remediation](remediation/REMEDIATION-REPORT.md) reproduced and settled each one before the code met a real server, where no provider code had to change. Those reports are in Portuguese, and the history is kept as it happened, with one exception: before publication, a script we have no licence for and private details were taken out of the validation commits.

| Path | What is there |
|---|---|
| `internal/resources` | The four resources, ownership, recovery and typed refusals |
| `internal/client` | Connection rules and credentials |
| `internal/double`, `internal/acceptance` | The Virtax double, and 27 CLI test cases that run with both CLIs |
| `scripts` | Live check, its rehearsal, reproducible archives, code generation, licences |
| `validation` | Scripts, logs and the recording from the real cluster |
| `docs/development.md` | Development overrides, regenerating the clients, releasing |

## Thanks and licence

Thank you to the [Virtax](https://virtax.dev) and [Boxd](https://boxd.sh) teams: for Virtax and its open API, for the kernel headers and DKMS procedure for Boxd machines, and for US$30 of sponsored credits, on top of the credits every account gets. The validation used US$0.06. This is an independent project. They neither made nor endorsed it.

[Apache-2.0](LICENSE). See [NOTICE](NOTICE) and [THIRD_PARTY.txt](THIRD_PARTY.txt) for what the binaries contain, including the unmodified MPL-2.0 Terraform Plugin Framework. No Virtax server, kernel or guest code is included. Virtax, Boxd, OpenTofu, Terraform and Redis are names of their owners.
