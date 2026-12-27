# Resource and recovery guide

Set `stack_id` once in the provider and keep it unique across state files. `timeout` is a Go duration per operation, default 5m, minimum 1s. Each resource requires a stable `resource_key` and a nonempty `name`. Use a different key for each object. Names need not be unique. Optional `labels` is an authoritative string map, default empty. Tags stay unmanaged. Ordinary name and label edits use Update. Changing a key replaces the resource. Every resource returns its Virtax `id` and an attempt identifier `creation_id`.

## virtax_network

Creates an internal network. Optional `range` is a canonical IPv4 CIDR within the cluster's permitted addresses. Omit it to let Virtax allocate addresses. Changing it requires replacement. Externally routed networks are excluded. The provider never requests EVPN, ingress, port forwarding or a public address.

## virtax_disk

For creation choose exactly one origin.

| Field | Operation |
|---|---|
| `image` | FromImage with a public OCI reference. Use an immutable digest for repeatable deployments. |
| `empty = true` | Create an empty disk with required positive `size_bytes`. |
| `copy_from` | Copy another disk ID, including a Point's frozen boot disk. |

Changing the origin replaces a managed disk. Omit `size_bytes` for images and copies unless the desired capacity is known. The returned size is the actual capacity in bytes. A larger size invokes Grow. Shrink is rejected at plan and checked against live capacity before Grow. If a new image or copy already exceeds the requested size, the disk exists and the diagnostic provides its ID for recovery. `ready` reflects the server response. A failed or doubtful result stops the creation wait.

Imported disks have no creation origin. Omit all three source fields in their configuration. Even a copied disk can retain the original image's metadata. Adding a source to an imported disk is blocked. To replace it intentionally, create a separately addressed disk with a new key and review consumers first. Frozen disks remain under Point ownership.

## virtax_machine

Set `disk_id` to an independent writable boot disk. Ordinary machines boot an OCI image's configured command. Use a long-running image. Optional `network_id` creates one interface named `eth0` with external egress explicitly disabled. The provider reads `address` and `phase`. It waits for running on create. Application readiness and subsequent power changes are separate from the resource lifecycle.

For OCI starts, `cpus` defaults to 1 and `memory_bytes` to 1073741824. Optional `max_cpus` and `max_memory_bytes` set growth limits at creation. Without a limit Virtax uses the initial size. Change CPU or memory in place on running machines within their limits. Explicitly changing a maximum, boot disk, network or Point replaces the machine.

For a fork, set `point_id` and use a separate disk copied from `virtax_point.<name>.disks["boot"]`. Omit CPU, memory and maxima. Virtax inherits the captured shape and process state. Use a source with just a boot disk and matching network device layout. Virtax checks compatibility. `Placed.from` is a transient resume target, so import cannot recover `point_id`. Omit it on import. The MVP does not reconstruct extra devices, EFI starts or guest configuration.

Destroy requests a graceful Stop, waits for stopped and then calls Machine.Remove. Virtax can end the guest after its grace period. No disk removal is issued by the machine resource.

## virtax_point

Set `machine_id` for a running, paused or hibernated source. Machine.Capture records a Point. Wait for `ready` and use the computed `disks` map keyed by device name. Changing the optional `revision` string explicitly replaces the Point and may replace dependent copies and forks. Do not use a timestamp. Changing the source ID also replaces the Point. Name or label changes use Point.Update. An imported Point has no local revision. Point.Remove also releases its own frozen disks by Virtax design.

## Ownership, import and uncertain writes

Three reserved labels identify an object. The provider writes `stack_id`, `resource_key` and a random `creation_id`. Reads and writes check the ID and ownership markers. If a marker changes unexpectedly, inspect the cluster and state before correcting ownership. Labels help detect mistakes. They cannot enforce authorization. Use cluster access controls and one state writer. The API provides no atomic compare-and-delete guard. A concurrent writer could race a check.

Before importing an external object, independently confirm ownership and prepare matching `stack_id` and `resource_key` labels in Virtax, preserving its other labels. The optional existing `creation_id` is retained. Import reads the object by ID without modifying it. Match the HCL to the actual object and inspect the next plan for replacement. Examples below assume matching addresses and known shell variables.

```sh
tofu import virtax_network.private "$NETWORK_ID"
tofu import virtax_disk.scratch "$DISK_ID"
tofu import virtax_machine.source "$MACHINE_ID"
tofu import virtax_point.warm "$POINT_ID"
tofu plan
```

A create checks for existing stack and key matches. Any pre-existing match blocks submission. A lost response triggers one bounded List. Only one matching ID with the current attempt token can be reconciled. Otherwise inspect the labels, wait for visibility and import the confirmed object before applying again. For disks remove source inputs from the import configuration. For machines omit unavailable fork provenance. Keep the original state backup securely. Never run a second apply while the first outcome is uncertain.

The provider has no exactly-once guarantee across concurrent processes or stale reads. A missing object during refresh can produce a new creation plan. Authorization errors, unavailable services and unexpected typed missing-object details retain state. Inspect failed updates and deletes with a fresh plan. No create, capture or removal is retried by provider code.
