# Resource and recovery guide

Set `stack_id` once in the provider and keep it unique across state files. `timeout` is a Go duration per operation, default 5m, minimum 1s. Each resource requires a stable `resource_key` and a nonempty `name`. Use a different key for each object. Names need not be unique. Optional `labels` is an authoritative string map, default empty. Tags stay unmanaged. Ordinary name and label edits use Update. Changing a key replaces the resource. Every resource returns its Virtax `id` and an attempt identifier `creation_id`.

Virtax limits are checked at plan: 128 characters for a name, 63 for a label key, 255 for a label value and 64 labels, three of which this provider uses.

## virtax_network

Creates an internal network. Optional `range` is a canonical IPv4 CIDR within the cluster's permitted addresses. Omit it to let Virtax allocate addresses. Changing it requires replacement. Externally routed networks are excluded. The provider never requests EVPN, ingress, port forwarding or a public address.

## virtax_disk

For creation choose exactly one origin.

| Field | Operation |
|---|---|
| `image` | FromImage with a public OCI reference. Use an immutable digest for repeatable deployments. |
| `empty = true` | Create an empty disk with required positive `size_bytes`. |
| `copy_from` | Copy another disk ID, including a Point's frozen boot disk. |

Changing the origin replaces a managed disk. Omit `size_bytes` for images and copies unless the desired capacity is known. The returned size is the actual capacity in bytes. A larger size invokes Grow. Shrink is rejected at plan and checked against live capacity before Grow. If a new image or copy already exceeds the requested size, the create fails, the diagnostic names the disk and the state keeps it as tainted. `ready` reflects the server response. A failed or doubtful result stops the creation wait.

Virtax does not report how a disk was made, so an imported disk has no known origin. Omit all three source fields in its configuration. Adding one is refused at plan. Frozen disks remain under Point ownership.

## virtax_machine

Set `disk_id` to an independent writable boot disk. Ordinary machines boot an OCI image's configured command. Use a long-running image. Optional `network_id` creates one interface named `eth0` with external egress explicitly disabled. The provider reads `address` and `phase`. It waits for running on create. Application readiness and subsequent power changes are separate from the resource lifecycle.

For OCI starts, `cpus` defaults to 1 and `memory_bytes` to 1073741824. Optional `max_cpus` and `max_memory_bytes` set growth limits at creation. Without a limit Virtax uses the initial size. Change CPU or memory in place on running machines within their limits. The guest brings an added processor up by itself, 0.7 to 0.9 seconds after the apply when we measured it. Explicitly changing a maximum, boot disk, network or Point replaces the machine.

Memory moves in steps of 128 MiB (134217728 bytes). `max_memory_bytes` counts them from `memory_bytes` at creation, a resize from the current memory. A value between two steps is refused at plan with the nearest two that work. If a value is only known during apply, it is checked before the create is sent.

Power is not managed. If a machine is not running, refresh warns with its ID and phase, and the plan shows no change. Start it with `vx machine start` or replace it.

For a fork, set `point_id` and use a separate disk copied from `virtax_point.<name>.disks["boot"]`. Omit CPU, memory and maxima. Virtax inherits the captured shape and process state. Use a source with just a boot disk and matching network device layout. Virtax checks compatibility. `Placed.from` is a transient resume target, so import cannot recover `point_id`. Omit it on import. The MVP does not reconstruct extra devices, EFI starts or guest configuration.

Destroy requests a graceful Stop, waits up to 30 seconds for it to be confirmed and then calls Machine.Remove until Virtax accepts it or `timeout` passes. Virtax refuses Remove while the machine may still run and allows it when the worker is dead. If the time passes, the machine stays in state and destroy can be repeated. Virtax can end the guest after its grace period. No disk removal is issued by the machine resource.

## virtax_point

Set `machine_id` for a running, paused or hibernated source. Machine.Capture records a Point. Wait for `ready` and use the computed `disks` map keyed by device name. Changing the optional `revision` string explicitly replaces the Point and may replace dependent copies and forks. Do not use a timestamp. Changing the source ID also replaces the Point. Name or label changes use Point.Update. An imported Point has no local revision, and setting one is refused at plan. Point.Remove also releases its own frozen disks by Virtax design.

## Ownership, import and uncertain writes

Three reserved labels identify an object. The provider writes `stack_id`, `resource_key` and a random `creation_id`. Reads and writes check the ID and ownership markers. If a marker changes unexpectedly, inspect the cluster and state before correcting ownership. Labels help detect mistakes. They cannot enforce authorization. Use cluster access controls and one state writer. The API provides no atomic compare-and-delete guard. A concurrent writer could race a check.

### Import

Before importing an external object, independently confirm ownership and prepare matching `stack_id` and `resource_key` labels in Virtax, preserving its other labels. The optional existing `creation_id` is retained. Import reads the object by ID and changes nothing on the server. In every command here `terraform` can stand for `tofu`.

```sh
tofu import virtax_network.private "$NETWORK_ID"
tofu import virtax_disk.scratch "$DISK_ID"
tofu import virtax_machine.source "$MACHINE_ID"
tofu import virtax_point.warm "$POINT_ID"
tofu plan
```

Virtax does not report a disk's source, the Point a machine was started from or a Point's revision. Leave `image`, `empty`, `copy_from`, `point_id` and `revision` out for imported objects. The provider does not guess them.

**An imported object is never replaced.** If the configuration would replace it, the plan fails, lists each argument with the value the object has, and plans nothing. To replace one on purpose:

1. Make the configuration match, so that the plan is empty.
2. Run `tofu destroy -target=ADDRESS` and review what depends on it.
3. Restore the argument and apply.

An explicit `destroy` still removes an imported object, and so does deleting its block. Use `tofu state rm` to let go of one without removing it.

### When a create fails

| Message | What happened | What to do |
|---|---|---|
| created, completion unconfirmed | The object exists. State has it, tainted. | Apply replaces it and destroy removes it. If it turns out healthy, `tofu untaint ADDRESS` keeps it. |
| outcome unknown for creation_id … | The answer was lost and the object did not show up within 30 seconds. State has nothing. | Search Virtax for the `stack_id` and `resource_key` labels. Import a match. Apply again only when there is none. |
| resource_key already present | An object of this stack has the key. No create was sent. | The message has its ID. Inspect it, then import it or remove it with `vx`. For an imported disk leave its source out of the configuration, as under Import. |

An interrupt (Ctrl-C) during a create counts as the first or second row. Wait for the CLI to finish. Killing it before it writes the state can leave an object that only the labels identify, which the third row then reports.

### What is repeated

Reads are repeated for up to 10 seconds while the API is unavailable. A write is repeated for up to 10 seconds only after Virtax states by type that it did not happen: no leader (`NoLeader`), or a disk that a worker is still releasing (`DiskNotLetGo`). A create whose outcome is unknown is never sent again. Remove is repeated until `timeout`, with ownership read again each time. IDs are never reused, so a repeat cannot reach another object.

This is not exactly-once. Virtax takes no idempotency key and has no compare-and-delete. Concurrent runs with the same stack can still race. Use one state writer. State forgets an object only when Virtax names that object as missing twice in a row. A bare NotFound, as a proxy might send, keeps it.

### create_before_destroy

Two objects of one stack cannot share a `resource_key`, or a lost answer could not be told from a duplicate. A replacement with `create_before_destroy` is therefore refused before anything changes. Give each generation its own key, for example `resource_key = "warm-${var.revision}"`. Destroy-then-create, the default, needs nothing.
