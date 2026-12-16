# Provider inventory

Discovery date: 2026-12-16

## Target and evidence

| Item | Result |
| --- | --- |
| Live endpoint | Configured externally; discovery used authenticated `GET` requests only after `POST /api/auth/login` |
| Live version | `0.3.1` |
| Live commit | `336525616b4cfbb9f5b4f5139a2addcabdfa03a5` (`v0.3.1-310-g33652561`) |
| Live cluster protocol | `11` |
| Matching source | Upstream `AlchemillaHQ/Sylve` checked out at the exact live commit |
| API description | `docs/swagger/swagger.json` plus `internal/handlers/routes.go` and handler request structs |
| Live OpenAPI size | 403 documented paths, 524 GET/POST/PUT/PATCH/DELETE operations, 193 GET operations |
| `v0.3.1` tag size | 302 documented paths, 394 operations, 136 GET operations |
| Provider framework | `terraform-plugin-framework` v1.16.1; no framework migration |
| Previous provider target | README said Sylve 0.3.1 and provider 0.2.0, but did not pin a Sylve commit |

The live API did not serve Swagger/OpenAPI at the common unauthenticated paths.
The checked-out source is therefore the schema authority, with selected response
shapes confirmed by authenticated GETs. A discovery script queried 57
non-parameterized, non-streaming GET paths. Scalar values were discarded and
only normalized JSON type shapes and HTTP statuses were retained under `/tmp`;
credentials and the login token were not retained.

## Existing managed resources

| Terraform object | Sylve endpoint(s) | Schema fields | Lifecycle and test coverage |
| --- | --- | --- | --- |
| `sylve_vm` resource | `GET/POST /vm[/<rid>]`; `PUT /vm/<rid>/options/name`; `PUT /vm/<rid>/options/cloud-init`; `POST /vm/<rid>/storage`; `POST /vm/templates/<template>/vms`; lifecycle task GETs; `DELETE /vm/<rid>` | Inputs: `rid`, `name`, `template_id`, `disk_pool`, `disk_size_bytes`, `disk_type`, `iso_id`, `switch_name`, `ipv4_cidr`, `ipv4_gateway`, `cloud_init_user_data`, `memory_bytes`, `cores`, `rewrite_cloud_init_identity`, deletion flags. Computed: record identity, RAM and CPU topology. | Create/read/update name/delete/import; async create polling; 404 removes state; replacement for provisioning inputs. Client transport has mock HTTP tests. Resource CRUD has no acceptance test because it mutates state. |
| `sylve_jail` resource | `GET/POST /jail[/<ctid>]`; `PUT /jail/<ctid>/options/name`; `POST/PATCH /jail/<ctid>/networks`; `PUT /zfs/datasets/filesystem/<guid>`; `POST /jail/templates/<template>/jails`; lifecycle task GETs; `DELETE /jail/<ctid>` | Inputs: `ctid`, `name`, `template_id`, `pool`, `base`, `bootstrap_name`, `switch_name`, `ipv4_cidr`, `ipv4_gateway`, `dhcp`, `root_quota_bytes`, deletion flag. Computed: record identity and root dataset GUID. | Create/read/update name/delete/import; async create polling; 404 removes state; replacement for provisioning inputs. Client transport has mock HTTP tests. Resource CRUD has no acceptance test because it mutates state. |
| `sylve_container` resource | `GET/POST /container[/<ocid>]`; `PUT /container/<ocid>`; `PATCH /container/<ocid>/options`; lifecycle task GETs; `DELETE /container/<ocid>?deleteVolumes=<bool>` | Inputs include OCID, name/title/description, pool, OCI image/OS, process configuration, environment, container network/IP/ports, mounts, restart policy, resource limits, boot ordering, stack metadata, and deletion behavior. Computed fields include record identity, runtime state/ID, usage, update digest, pending creation, and timestamps. | Asynchronous create/spec-update/delete polling; synchronous option update; read/import; 404 removes state; record identity guards OCID reuse. Mock HTTP task coverage and non-mutating OpenTofu schema planning pass. Live mutation acceptance remains intentionally deferred. |

The VM and jail resources preserve the 0.2.0 public schema. Container support is
additive and follows the exact live source contract; unverified mutation behavior
is called out explicitly. Other managed-resource gaps are in
[gap-analysis.md](gap-analysis.md).

## Provider configuration

| Attribute | Environment fallback | Notes |
| --- | --- | --- |
| `endpoint` | `SYLVE_ENDPOINT` | HTTPS by default; accepts an origin or URL ending in `/api` |
| `token` | `SYLVE_TOKEN` | Sensitive; avoids login |
| `username` | `SYLVE_USERNAME` | Used with password when no token is supplied |
| `password` | `SYLVE_PASSWORD` | Sensitive |
| `auth_type` | `SYLVE_AUTH_TYPE` | `sylve` or `pam`; defaults to `sylve` |
| `ca_file` | `SYLVE_CA_FILE` | Adds a PEM CA to system roots |
| `insecure` | `SYLVE_INSECURE` | Explicitly enables HTTP or disables HTTPS certificate verification; conflicts with `ca_file` |

## Read-only data sources

`data_json` is canonical JSON containing the API response's `data` envelope. It
is marked sensitive because several API objects can contain private host or guest
configuration. Users can consume it with `jsondecode` without the provider
flattening unstable API internals into Terraform's public schema.

| Terraform data source | GET endpoint | Exposed fields | Coverage |
| --- | --- | --- | --- |
| `sylve_node` | `/info/node` | Typed: hostname, version, commit, cluster protocol, logical cores, RAM, disk and guest IDs | Real live shape; mock transport exercised indirectly |
| `sylve_api` | User-supplied API-relative path | `path`, sensitive `data_json` | GET-only; URL validation unit tested |
| `sylve_vms` | `/vm` | sensitive `data_json` | Live HTTP 200 shape captured |
| `sylve_vm_templates` | `/vm/templates` | sensitive `data_json` | Live HTTP 200 shape captured |
| `sylve_jails` | `/jail` | sensitive `data_json` | Live HTTP 200 shape captured |
| `sylve_jail_templates` | `/jail/templates` | sensitive `data_json` | Live HTTP 200 shape captured |
| `sylve_containers` | `/container` | sensitive `data_json` | Live HTTP 200 shape captured |
| `sylve_container` | `/container/<ocid>` | Typed OCID, name, title, description, pool, image, OS, runtime state and update availability; sensitive `data_json` | Source-backed typed detail read; live collection is currently empty |
| `sylve_container_ports`, `sylve_container_networks` | `/container/ports`, `/container/networks` | sensitive `data_json` | Live HTTP 200 shapes captured after enabling containers |
| `sylve_container_catalog`, `sylve_container_registry_credentials` | `/container/catalog`, `/container/registry-credentials` | sensitive `data_json`; Sylve omits credential passwords | Live HTTP 200 shapes captured after enabling containers |
| `sylve_cluster`, `sylve_cluster_nodes` | `/cluster`, `/cluster/nodes` | sensitive `data_json` | Live shape captured where available |
| `sylve_backup_jobs`, `sylve_backup_targets`, `sylve_replication_policies` | `/cluster/backups/jobs`, `/cluster/backups/targets`, `/cluster/replication/policies` | sensitive `data_json` | Live status/shape captured |
| `sylve_certificates` | `/certificates` | sensitive `data_json` | Live status/shape captured |
| `sylve_disks`, `sylve_smart_schedules` | `/disk`, `/disk/smart/self-test/schedules` | sensitive `data_json` | Live status/shape captured |
| `sylve_dynamic_dns_entries` | `/dynamic-dns/entries` | sensitive `data_json` | Live status/shape captured |
| `sylve_iscsi_initiators`, `sylve_iscsi_targets` | `/iscsi/initiators`, `/iscsi/targets` | sensitive `data_json` | Live status/shape captured |
| `sylve_mdns_records` | `/mdns/records` | sensitive `data_json` | Live status/shape captured |
| `sylve_network_interfaces`, `sylve_network_objects`, `sylve_network_switches` | `/network/interface`, `/network/object`, `/network/switch` | sensitive `data_json` | Live HTTP 200 shapes captured |
| `sylve_static_routes`, `sylve_dhcp_ranges`, `sylve_dhcp_leases` | `/network/route`, `/network/dhcp/range`, `/network/dhcp/lease` | sensitive `data_json` | Live status/shape captured; disabled services can return 404 |
| `sylve_firewall_traffic_rules`, `sylve_firewall_nat_rules` | `/network/firewall/traffic`, `/network/firewall/nat` | sensitive `data_json` | Live HTTP 200 shapes captured |
| `sylve_wireguard_clients` | `/network/wireguard/clients` | sensitive `data_json` | Conditional on service availability |
| `sylve_nfs_shares`, `sylve_samba_shares` | `/nfs/shares`, `/samba/shares` | sensitive `data_json` | Live status/shape captured |
| `sylve_notifications`, `sylve_notification_rules` | `/notifications`, `/notifications/rules` | sensitive `data_json` | Live status/shape captured |
| `sylve_system_settings`, `sylve_pci_devices`, `sylve_ppt_devices` | `/system/basic-settings`, `/system/pci-devices`, `/system/ppt-devices` | sensitive `data_json` | Live HTTP 200 shapes captured |
| `sylve_cloud_init_templates`, `sylve_downloads` | `/utilities/cloud-init/templates`, `/utilities/downloads` | sensitive `data_json` | Live HTTP 200 shapes captured |
| `sylve_zfs_pools`, `sylve_zfs_datasets`, `sylve_zfs_snapshots` | `/zfs/pools`, `/zfs/datasets`, `/zfs/snapshots` | sensitive `data_json` | Live HTTP 200 shapes captured |
| `sylve_zfs_periodic_snapshot_jobs`, `sylve_zfs_scrub_schedules` | `/zfs/datasets/snapshot/periodic`, `/zfs/pools/scrub/schedules` | sensitive `data_json` | Live status/shape captured |

Parameterized reads such as a single guest, pool-specific jail bootstraps,
per-target readiness, per-job events, and usage/history endpoints are available
through `sylve_api`. Streaming, terminal, download and ticket endpoints are
intentionally excluded from Terraform data sources.

## Repository support files

Before this update the repository had no tests, `docs/` tree, changelog, generated
documentation, or data-source example. Documentation was a README plus VM/jail
provisioning examples. `tfplugindocs` and `golangci-lint` were not configured.
The canonical existing verification commands are `make test` and `make build`.
