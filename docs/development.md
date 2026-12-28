# Development

## Build and test

```sh
go mod verify
go build -trimpath -o bin/terraform-provider-virtax .     # add .exe on Windows
go vet ./...
VIRTAX_TEST_CLI=tofu go test -count=1 -v ./internal/acceptance
VIRTAX_TEST_CLI=terraform go test -count=1 -v ./internal/acceptance
```

The CLI tests start the provider as a real plugin process against the double on loopback port 7400. With `VIRTAX_TEST_ADDR=::1` a second run can go on at the same time. In PowerShell set `$env:VIRTAX_TEST_CLI` first.

## Development overrides

Save this as `.tools/dev.rc` with your absolute path, forward slashes on Windows too, and point `TF_CLI_CONFIG_FILE` at it:

```hcl
provider_installation {
  dev_overrides {
    "registry.terraform.io/virtax-declarative/virtax" = "/absolute/path/to/virtax-declarative/bin"
  }
  direct {}
}
```

Set `TF_VAR_stack_id`, and `VIRTAX_API=127.0.0.1` with no key for a plan of an empty state. Run `tofu validate` and `tofu plan` in `examples/fork`. Skip `init`, because no registry has a release. The address is a local one and is not registered.

## Regenerate the clients

The baseline is [Virtax v0.1.21](https://github.com/boxd-sh/virtax/releases/tag/v0.1.21) at `defc4b89c7bf02fb8206424f1e828d8444fabe9f`. The generator reads only the Apache-2.0 paths of its [REUSE manifest](https://github.com/boxd-sh/virtax/blob/v0.1.21/REUSE.toml). Use protoc 33.5 with its standard includes, and put GOBIN on PATH.

```sh
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.1
python scripts/generate.py
git diff --exit-code -- internal/proto
```

## Release

`python scripts/release.py` writes `dist/`: one archive per platform, the manifest and `SHA256SUMS`, in the layout both registries expect. The same commit and Go version give the same bytes. The hashes of 0.1.1 are in [CHECKSUMS](../remediation/CHECKSUMS.txt). `archive/` records the superseded 0.1.0. Do not use it.

Run `python scripts/licenses.py` after a dependency changes. Ship LICENSE, NOTICE and THIRD_PARTY.txt with every binary, as the archives do.

A registry also needs a public repository named `terraform-provider-virtax`, a registered namespace that matches the address in the code, and a detached signature of `SHA256SUMS` by the owner's GPG key. None of this has been done.

## Pictures and video

`media/source` draws them. It needs Node 22 or later, Chrome, ffmpeg and the Windows fonts Bahnschrift and Cascadia Mono.

```sh
node media/source/images.mjs media
node media/source/video.mjs validation/demo/live-demo.cast demo.mp4
```
