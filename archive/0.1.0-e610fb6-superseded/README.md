# Superseded build 0.1.0: do not use

These files were built from `e610fb6`, the commit that the audit examined. The provider in them can lose track of objects it has created (F-01) and plan the destruction of imported ones (F-03). They are kept as evidence only. The corrected build is `dist/`, version 0.1.1.

They used to be in `bin/`, which is now only for local development builds. The provider files have another name and no executable extension, so neither OpenTofu nor Terraform can find them. Their bytes are unchanged:

| File here | Was |
|---|---|
| `OLD-DO-NOT-USE_virtax-0.1.0_windows_amd64.bin` | `bin/terraform-provider-virtax.exe` |
| `OLD-DO-NOT-USE_virtax-0.1.0_linux_amd64.bin` | `bin/linux_amd64/terraform-provider-virtax` |
| `OLD-DO-NOT-USE_source-0.1.0.zip` | `bin/virtax-declarative-source.zip` |
| `workspace/` | A mirror, CLI configuration and example directory that still served 0.1.0 on this computer |

Git tracks this page and `SHA256SUMS`, not the files. The source is commit `e610fb6`.
