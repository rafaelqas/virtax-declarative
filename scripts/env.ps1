# Dot-source from PowerShell to use the workspace toolchain for this session.
$project = Split-Path -Parent $PSScriptRoot
$env:GOPATH = Join-Path $project '.tools/gopath'
$env:GOCACHE = Join-Path $project '.tools/cache'
$env:GOBIN = Join-Path $project '.tools/bin'
$env:PATH = "$(Join-Path $project '.tools/go/bin');$env:GOBIN;$env:PATH"
