# Operator checklist

For whoever provides or operates the cluster for a live check of Virtax Declarative 0.1.1. It was used on 27 December 2026, and what the real cluster taught us is [in the report](../validation/LIVE-VALIDATION.md). [Live check and demo](demo.md) has the commands.

## 1. What we ask of the cluster

- [ ] **Dedicated.** Nobody else creates, changes or removes anything during the run. The check compares the whole inventory and fails otherwise.
- [ ] **Virtax v0.1.21**, the version the provider and the check are built for. Pin it: `version = "0.1.21"` in the installer file, not `latest`.
- [ ] One host is enough (`installer/single-node.example.toml`): Ubuntu 24.04 or later, Debian 13, Fedora 43 or RHEL 10 family, x86-64 or arm64, `/dev/kvm`, a generic kernel 6.17 or later with headers and DKMS, passwordless sudo over SSH. On a rented VM, ask for nested virtualization.
- [ ] **API over TLS** at a DNS name (`[cluster.api] hostname`), ports 80 and 443 reachable. Without a name, SSH access to a control node for a tunnel.
- [ ] Outbound HTTPS from the host to Docker Hub for two public images, by digest, for amd64 and arm64: `docker.io/library/redis@sha256:7f7d30b7…` (7.4.12-alpine) and `docker.io/library/postgres@sha256:00bac32e…` (17.12, about 170 MB, never started). The external objects in section 4 use a small third one, busybox.
- [ ] No public ingress to the machines. The Redis in the demo has no password.

## 2. Resource limits

Highest use at one time, on top of Virtax itself and of the external objects in section 4:

| Resource | Amount |
|---|---|
| Machines | 2, each 1 vCPU and 1 GiB. The source may grow to 2 vCPU, and the check does not ask for it |
| Networks | 1, no public address |
| Points | 1 |
| Disks | 5: base, clone, scratch (1, then 2 GiB), one short-lived test disk, one frozen by the Point |
| Capacity | An image disk has a nominal 10 GiB in the Virtax guide. Copies share blocks. 64 GiB of pool, the installer's example, is ample |
| Host | 4 vCPU and 8 GiB of memory leave room. This is our estimate, not a Virtax figure |

- [ ] Agree on a spending limit and an end time **before** the run. Allow an hour with setup and recovery. The rehearsal takes one to two minutes, and real timings are unknown.
- [ ] Name who shuts the host down at the end time, whatever the result. The check removes Virtax objects, never the host.

## 3. The computer that runs it

- [ ] Linux (glibc 2.34 or later), macOS or Windows. The live runs were made on the control node itself, under a minute each, and from Windows through a tunnel to another continent, six and a half minutes.
- [ ] `vx version` says v0.1.21. OpenTofu 1.13.13 or Terraform 1.14.6. Python 3.9 or later.
- [ ] The provider binary for this platform, its hash compared with [CHECKSUMS](../remediation/CHECKSUMS.txt).
- [ ] An API key made for this run. A person signed in to Virtax makes one with an expiry: `vx key create --help`. An API key cannot make another, so on a new cluster without sign-in run `sudo virtax-control --config /etc/virtax/control.toml key --name rc1-check` on the control node. That key has no expiry: revoke it. Enter it without echo. Never put it in a file, a command line or a chat.
- [ ] `TF_LOG` unset. No screen sharing while the key is entered.
- [ ] Enough disk and a power supply. A run cut off by sleep or a closed terminal needs manual recovery.
- [ ] `python3 scripts/verify.py` ends with OFFLINE CHECKS PASSED.

## 4. External objects to watch over

They stand for somebody else's property. The check proves that all four stay untouched. Make them by hand, apart from the check:

```sh
vx network create --name theirs
vx disk from-image docker.io/library/busybox:1.37 --name theirs   # note the disk's ID
vx disk wait DISK_ID
vx machine create DISK_ID --name theirs --cpus 1 --memory 512M -- sleep 1000000
vx machine capture MACHINE_ID --name theirs                       # note the Point's ID
vx point wait POINT_ID
```

- [ ] `vx --json network list`, and the same for `disk`, `machine` and `point`, show them. Keep a copy, and write down the five IDs: network, disk, machine, Point and the disk frozen by the Point.

## 5. Go or no-go

- [ ] Sections 1 to 4 are done, and somebody who can reach the host is available.
- [ ] Everybody knows the stop rule: after a failure nobody starts a second run before [After a failure](demo.md#after-a-failure) is through.

## 6. During the run

- [ ] Start it once and leave the cluster alone. To stop, press Ctrl-C **once** and wait. Do not close the terminal.
- [ ] One step stops an apply on purpose. An “interrupted” line there is expected.

| What you see | What to do |
|---|---|
| “the cluster is in use by somebody else” | Nothing was made. Find out who. |
| No room, or the pool is full | Do not raise limits in a hurry. Recover, then agree on new ones. |
| “worker” trouble or a machine that does not stop | Destroy can be repeated. Virtax allows removal once it knows that the worker is dead. |
| “ORPHAN” | A serious defect of the provider. Keep the directory and the server as they are, and tell us. |
| “EXTERNAL OBJECTS DIFFER” or “planning changed the server” | Stop. Do not clean up before both sides have looked. |

## 7. Afterwards

Keep this order. The external objects go last, because the comparison needs them.

**Prove**

- [ ] Exit 0, or recovery finished and `verify.py --compare DIRECTORY` exits 0. Both are the same for OpenTofu and Terraform.
- [ ] Compare the four lists with the copy from section 4 yourself. This is the only check that does not depend on our code.
- [ ] Read `report/` and save it away from the host.

**Remove the external objects**, by the IDs written down in section 4:

```sh
vx machine stop MACHINE_ID --wait && vx machine remove MACHINE_ID   # its disk stays
vx point remove POINT_ID                                            # takes its frozen disk with it
vx disk remove DISK_ID                                              # refused while the machine exists
vx network remove NETWORK_ID
```

- [ ] `vx --json machine list`, `point`, `disk` and `network` are empty, or show only what was there before section 4. No frozen disk is left.

**Close access**

- [ ] Revoke the key: `vx key revoke KEY_ID`. This needs the cluster, so do it before the host goes.
- [ ] Close the tunnel and unset `VIRTAX_API_KEY`.

**End the bill.** Virtax removes no host, and an empty cluster costs the same as a full one.

- [ ] Whoever owns the host **deletes** it. At many providers a stopped server is still billed.
- [ ] Delete what was rented with it: volumes, snapshots, reserved addresses, DNS records.
- [ ] Look at the provider's console: no server, volume or address of this test is left.
- [ ] Get the final amount, or a written confirmation from the sponsor that billing ended and when. Write down who confirmed it.
- [ ] Look again at the next billing cycle.

**Record**

- [ ] The result as it is. INCOMPLETE is not a pass.
- [ ] Keep `private/` to yourself and delete it when the result is settled.
