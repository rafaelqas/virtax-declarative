# Virtax Declarative

Independent OpenTofu and Terraform provider for Virtax networks, disks, machines and Points. It uses Terraform Plugin Framework and protocol 6. All resource operations call generated Go gRPC clients directly.

**Status** Local MVP, 0.1.1. Both CLIs exercise the provider against a gRPC test double on Windows and Linux. Nothing has run against a real cluster. Guest continuity, placement, storage and TLS still need that. See [results](docs/results.md), the independent [audit](audit/AUDIT-REPORT.md) and its [remediation](remediation/REMEDIATION-REPORT.md).

The [fork example](examples/fork/main.tf) runs a Redis source machine and captures a Point. A separate disk copies the frozen boot device. A second machine resumes from the Point with its own boot disk and network address.

```hcl
resource "virtax_point" "warm" {
  resource_key = "warm"
  name         = "redis-warm"
  machine_id   = virtax_machine.source.id
  revision     = var.revision
}

resource "virtax_disk" "clone" {
  resource_key = "clone"
  name         = "redis-clone"
  copy_from    = virtax_point.warm.disks["boot"]
}

resource "virtax_machine" "fork" {
  resource_key = "fork"
  name         = "redis-fork"
  disk_id      = virtax_disk.clone.id
  network_id   = virtax_network.private.id
  point_id     = virtax_point.warm.id
}
```

## Try it locally

Use Go 1.27.5, OpenTofu 1.13.13 and Python 3.12 or later. Terraform 1.14.6 is optional. Generated bindings are checked in. On the prepared Windows workspace, run `. ./scripts/env.ps1` in PowerShell to select the project-local toolchain. On a fresh checkout put the tools on PATH.

```sh
go mod verify
go build -trimpath -o bin/terraform-provider-virtax .
go test -count=1 ./...
go vet ./...
python scripts/verify.py
```

On Windows give the binary a `.exe` extension. The script builds its own filesystem mirror in a new ignored directory under `evidence/`. It runs init, validation, schema inspection and an initial plan. Expect seven creates, including a detached disk for testing growth. This mode needs no login or server.

For an actual CLI apply against a local, in-memory gRPC double, leave loopback port 7400 free and run these commands sequentially. Each test builds the provider, uses disposable state and overrides the child process environment. No Virtax workloads run.

```sh
VIRTAX_TEST_CLI=tofu go test -count=1 -v ./internal/acceptance
VIRTAX_TEST_CLI=terraform go test -count=1 -v ./internal/acceptance
```

In PowerShell use `$env:VIRTAX_TEST_CLI = "tofu"` before the test and `Remove-Item Env:VIRTAX_TEST_CLI` afterwards. With `VIRTAX_TEST_ADDR=::1` a second run can go on at the same time.

`python scripts/simulate.py --all` rehearses the live check against the double. Two scenarios are healthy. Each of the others breaks one promise, such as leaked disks or memory shared between source and fork, and the check has to notice it.

## Install

No registry has this provider yet. `python scripts/release.py` writes `dist/` with one archive per platform and `SHA256SUMS`, in the layout both registries expect. The same commit and Go version give the same bytes. Expected hashes are in [CHECKSUMS](remediation/CHECKSUMS.txt).

Install from `dist/` only. `bin/` is for your own development builds, and `archive/` keeps the superseded 0.1.0 as evidence. Do not use it.

Compare the hash, then put the archive, still zipped, in a filesystem mirror:

```text
MIRROR/registry.terraform.io/virtax-declarative/virtax/terraform-provider-virtax_0.1.1_linux_amd64.zip
```

Name the mirror in the file that `TF_CLI_CONFIG_FILE` points to and run `tofu init` or `terraform init`:

```hcl
provider_installation {
  filesystem_mirror {
    path    = "/absolute/path/to/MIRROR"
    include = ["registry.terraform.io/virtax-declarative/*"]
  }
  direct {
    exclude = ["registry.terraform.io/virtax-declarative/*"]
  }
}
```

Publishing needs a public `terraform-provider-virtax` repository, the archives as a release and a signature by the owner's GPG key: `gpg --detach-sign dist/terraform-provider-virtax_0.1.1_SHA256SUMS`. The `virtax-declarative` namespace has to be registered first. None of this has been done.

## Develop with dev_overrides

Build the executable into `bin/`. Save the following as `.tools/dev.rc` and replace the path with your absolute bin directory. Use forward slashes on Windows. Both CLIs use the explicit provider address in the example. It is a local development address with no published package.

```hcl
provider_installation {
  dev_overrides {
    "registry.terraform.io/virtax-declarative/virtax" = "/absolute/path/to/virtax-declarative/bin"
  }
  direct {}
}
```

Set `TF_CLI_CONFIG_FILE` to the absolute path of this file in the current shell. Set `TF_VAR_stack_id` to a unique, stable name for this state. For a local empty-state plan use `VIRTAX_API=127.0.0.1` and leave the key unset. From `examples/fork` run `tofu validate` and `tofu plan`. Skip init with overrides because the registry has no release. Use the mirror script above to test init. Avoid overrides for production.

## Connect to Virtax

Use the public API form `VIRTAX_API=https://api.example.org` with a DNS name only. The client verifies server identity with system roots on port 443 and sends the environment-only `VIRTAX_API_KEY` as bearer metadata. Supply it through a secret manager. The only cleartext targets allowed are literal loopback addresses `127.0.0.1` and `::1` on 7400 for a local double or a trusted tunnel. Check the listener before forwarding credentials. Direct remote control nodes and leader discovery are outside this version.

Virtax serves its control API in cleartext unless `[cluster.api]` gives it a name and a certificate. For a cluster without one, open a tunnel to the address the control node listens on, `ssh -N -L 127.0.0.1:7400:LISTEN_ADDRESS:7400 USER@CONTROL_NODE`, and set `VIRTAX_API=127.0.0.1`. A private IP or internal name is refused on purpose, because the key would cross the network in cleartext.

Keep credentials out of HCL, names, labels, image references and command arguments. State and saved plans contain ordinary inputs and resource metadata. Protect them and leave trace logging disabled.

Read the [resource and recovery guide](docs/resources.md) before applying. Use a dedicated authorized cluster, the matching `vx` CLI and the [live procedure](docs/demo.md) to verify Redis memory continuity, convergence, drift, import, growth and cleanup. Live mode consumes resources and destroys its test stack on success. The [operator checklist](docs/operator-checklist.md) lists what the cluster needs. The [live validation report](validation/LIVE-VALIDATION.md) has the results on a real cluster.

There are no data sources. Refer to objects outside the stack by ID.

## Contracts and licensing

The official [installer provider](https://github.com/boxd-sh/terraform-provider-virtaxinstall) renders cluster configuration. This provider operates on an existing cluster. The baseline is [Virtax v0.1.21](https://github.com/boxd-sh/virtax/releases/tag/v0.1.21) at [defc4b89c7bf02fb8206424f1e828d8444fabe9f](https://github.com/boxd-sh/virtax/tree/defc4b89c7bf02fb8206424f1e828d8444fabe9f). See the [control API](https://github.com/boxd-sh/virtax/tree/v0.1.21/control/api/proto/virtax/control), [SDKs](https://github.com/boxd-sh/virtax/tree/v0.1.21/sdk), [Python reference](https://docs.virtax.dev/reference/python-sdk) and [Points guide](https://docs.virtax.dev/concepts/points).

To regenerate, use protoc 33.5 with its standard includes, Python and Git. Put GOBIN on PATH.

```sh
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.1
python scripts/generate.py
git diff --exit-code -- internal/proto
```

[Apache-2.0](LICENSE) applies to the independent provider. The generator uses the Apache-2.0 paths in the upstream [REUSE manifest](https://github.com/boxd-sh/virtax/blob/v0.1.21/REUSE.toml). No Virtax core or kernel code is linked. This project relies on no company-size exception. The unmodified Plugin Framework is [MPL-2.0](https://github.com/hashicorp/terraform-plugin-framework/blob/v1.19.0/LICENSE). Include [NOTICE](NOTICE), [third-party licenses](THIRD_PARTY.txt), LICENSE and corresponding dependency source access with redistributed binaries. Run `python scripts/licenses.py` for the target platform. The server, CLIs and Redis image are separately obtained components.
