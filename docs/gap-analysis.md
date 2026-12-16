# Sylve API gap analysis

Target: live Sylve `0.3.1`, commit
`336525616b4cfbb9f5b4f5139a2addcabdfa03a5` (`v0.3.1-310-g33652561`).

This report distinguishes read coverage from declarative lifecycle coverage. The
provider now has a GET-only data-source path for the current API surface and a
source-backed container resource, but it is **not yet at full managed-resource
parity**. No create, update, or delete request was sent to the production node;
container lifecycle behavior was implemented from the exact source contract and
mock HTTP tests. The unresolved lifecycle questions at the end still require a
disposable mutation-capable fixture.

## Priority 1: compatibility and broken behavior

### Addressed

1. Provider authentication was environment-only. `token`, `username`,
   `password`, and `auth_type` are now provider attributes with the established
   environment variables as fallbacks.
2. Provider connections required HTTPS even though the live instance uses HTTP.
   `insecure` is now an explicit opt-in for HTTP or untrusted HTTPS. The secure
   default is unchanged.
3. Data sources were not configured with the API client. Provider configuration
   now populates both resource and data-source clients.
4. Successful HTTP 204 responses were decoded as malformed envelopes. The client
   now handles 204 correctly when no response object is expected.
5. There was no automated client coverage. Login, token authentication, API
   errors, 204 responses, connection validation, and GET-path validation now
   have mock HTTP tests.

### Current managed-resource endpoints

All paths currently called by `sylve_vm` and `sylve_jail` still exist at the live
commit. Fresh jail creation at this commit supports `?async=true` and returns a
lifecycle task, matching the provider. This is important: the numbered
`v0.3.1` tag created jails synchronously, but the live node is 310 commits newer.
No removed or renamed endpoint used by the current provider was found against
the exact live source.

The remaining compatibility risk is unverified mutation behavior. Existing VM
and jail acceptance tests do not exist, and the production node cannot be used
to create, rename, clone, or delete a guest.

## Priority 2: missing fields and child objects

### `sylve_vm`

The VM resource exposes provisioning conveniences and rename only. Current VM
responses and handlers additionally expose or mutate:

- description;
- CPU sockets, cores, threads, pinning and RAM in place;
- boot ROM, boot order, time offset, ACPI/APIC, serial console;
- start-at-boot, start order, wake-on-LAN and shutdown wait time;
- TPM emulation, `ignoreUMSR`, QEMU guest agent and extra bhyve options;
- VNC enablement, port, bind address, password, resolution and wait policy;
- PCI passthrough devices;
- cloud-init user-data, metadata and network config as first-class fields;
- multiple storage devices, ISO attachments, storage emulation and resize;
- multiple network devices, switch, MAC allocation, emulation, MTU and VLAN
  policy;
- snapshots, template conversion and replication state;
- computed runtime state, pending action, orphan/override flags and usage.

Many fields have dedicated in-place endpoints. Keeping them as replacement-only
would not match Sylve. VM storage, network, passthrough and snapshot objects are
better modeled as child resources so ordering and deletion are explicit.

### `sylve_jail`

The jail resource omits:

- hostname and description;
- jail type, ZFS clone source/mode and source metadata;
- fstab and resolv.conf;
- IPv4/IPv6 inheritance, DHCP, SLAAC, raw/object-backed addresses, MAC and VLAN
  policy;
- multiple network attachments and host interfaces;
- resource limits, cores, memory and CPU set;
- start-at-boot, start order and devfs ruleset;
- allowed options, clean environment, additional options and lifecycle hooks;
- metadata environment/meta values;
- additional storage mounts and dataset retention policy;
- snapshots, package operations, template conversion and replication state;
- computed runtime state, guest information, pending actions and usage.

As with VMs, network, storage and snapshot lifecycles should be child resources
rather than unordered nested blocks where Sylve gives each object an ID.

## Priority 3: persistent API objects with no managed resource

The exact live API contains persistent CRUD-like objects in these domains. The
new data sources can read their collections; dedicated Terraform resources are
still required for lifecycle parity.

| Domain | Managed-resource candidates |
| --- | --- |
| Containers | container networks and registry credentials remain candidates; `sylve_container` now manages the core container and its embedded spec/options, while image pull/build and runtime actions remain operations |
| Network | named objects, standard/manual switches, DHCP ranges, static routes, WireGuard clients, dynamic DNS entries, mDNS records |
| Firewall | traffic rules, NAT rules, aliases/configuration; advanced host firewall settings have pending keep/revert semantics |
| ZFS | filesystems, volumes, snapshots, periodic snapshot jobs, scrub schedules; pool construction and device changes are destructive workflows |
| File/storage services | NFS shares, Samba shares, iSCSI targets and initiators |
| Cluster | backup targets/jobs and replication policies; cluster formation, join/leave and event execution are workflows |
| Auth | users, groups, ACL groups, grants, realms and OIDC settings |
| Notifications | transports and rules |
| System | tunables, service state, usable pools, PCI passthrough selection and update settings |
| Certificates | imported/generated certificates and active certificate selection |
| Utilities | cloud-init templates and persistent download metadata |
| Directory services | Active Directory/Kerberos configuration has join/leave/recovery workflow concerns |

## Read-only and ephemeral API handling

The following should not become normal CRUD resources:

- guest start/stop/reboot/force-stop and console sessions;
- scrub, rollback, disk SMART test, pool device attach/detach/replace and volume
  flashing;
- ISO/image downloads, upload sessions, file-explorer batch operations and
  one-minute download tickets;
- package install/remove/update and container exec/terminal operations;
- backup/replication runs, retries and event progress;
- notification dismiss/test operations;
- cluster join keys, join/leave/reset and recovery actions;
- system update check/download/apply/rollback and reboot;
- telemetry, usage/history, dashboard, logs, SSE and WebSocket streams.

Stable GET results are available via a named collection data source or
`sylve_api`. Streaming and binary-download endpoints are deliberately excluded.
One-shot mutations should remain explicit external operations unless a future
provider adds action resources with clear idempotency and failure recovery.

## API response observations

Authenticated discovery used only GET after login. It confirmed real response
shapes for node info, guest collections/templates, containers, container ports,
container networks, catalog and registry credential metadata, network objects,
switches/routes/firewall, ZFS pools/datasets/snapshots, storage services,
system configuration/devices, certificates, cluster objects, notifications,
downloads and cloud-init templates. Some service-dependent collection paths can
return 404 or 503 when the subsystem is disabled. The provider reports these as
actionable API diagnostics rather than converting them to empty collections.

The upstream Swagger schema is incomplete for several generic `data` envelopes,
so collection data sources intentionally return canonical JSON instead of
inventing a Terraform object schema. `sylve_node` is typed because its live and
source shape is stable and contains no secret material.

## Breaking changes

None. Existing `sylve_vm` and `sylve_jail` names and attributes are unchanged.
HTTPS remains the default. Added provider attributes, data sources, and the new
`sylve_container` resource are additive. The provider version remains 0.3.0.

## Open questions requiring a disposable mutation-capable Sylve node

Do not guess these from handlers alone; each affects state identity, import,
update, or safe deletion.

1. Which CRUD domains should be enabled on the test node, and which pools,
   switches and address ranges may acceptance tests consume?
2. For each create endpoint, is the returned numeric ID/GUID stable across
   restarts and suitable as the Terraform import ID?
3. Which updates require the guest/service to be stopped, and what exact conflict
   status/message should trigger a retry versus a hard diagnostic?
4. Which deletes retain datasets, MAC objects, secrets, snapshots or remote
   replicas by default? Which query flags are safe provider defaults?
5. Are VM/jail child objects independently importable, and does deleting a child
   detach it, destroy its backing storage/object, or both?
6. How should asynchronous tasks be cancelled or recovered after provider
   timeout? Is retrying the original request idempotent?
7. Confirm under acceptance testing that Podman runtime IDs can change on spec
   recreation while Sylve OCID plus record identity remains stable, as the source
   contract indicates.
8. How should firewall and host-network keep/revert confirmation windows be
   represented so Terraform cannot accidentally strand the node?
9. How are cluster-owned objects redirected or leased when the provider connects
   to a non-owner node?
10. Which secret fields are write-only, masked, or omitted on read (VNC, Samba,
    notification transports, OIDC, registry and directory-service credentials)?
    Without this, drift suppression and import cannot be correct.
11. What are the valid ranges/defaults not encoded in Swagger for VLAN policy,
    CPU pinning, ZFS properties, schedule syntax and service-specific options?
12. Can a dedicated acceptance fixture be reset between tests, and may `TF_ACC`
    tests create/delete guests, datasets, switches and service records there?

Until those questions can be exercised, adding full CRUD would create plausible
but unverified behavior, contrary to the instruction to stop rather than guess.
