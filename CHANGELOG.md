# Changelog

## 0.1.1, release candidate 1, 27 December 2026

- Settles the 21 findings of the audit of 0.1.0: created objects stay tracked, unsafe plans are refused before any change, an import never leads to a replacement. See [BEFORE-AFTER](remediation/BEFORE-AFTER.md).
- Rewrites the live check so that it proves its claims against the server, with a rehearsal of fifteen scenarios.
- Adds reproducible archives and CI for both CLIs on Linux and Windows.
- Passed on a real Virtax 0.1.21 cluster. See [live validation](docs/live-validation.md).

## 0.1.0, 26 December 2026

First build: networks, disks, machines and Points. Superseded, do not use.
