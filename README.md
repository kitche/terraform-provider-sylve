# OpenTofu provider for Sylve

Version 0.3.0 targets the Sylve 0.3.1 development API at commit
`336525616b4cfbb9f5b4f5139a2addcabdfa03a5`, as reported by `/api/info/node`.
That build is 310 commits past the `v0.3.1` tag and exposes substantially more
API surface than the numbered release.
Use the endpoint of the Sylve node where the guests and templates are managed.
Guests are provisioned stopped by default. Start them in Sylve when ready, or
use the supported start-after-create option for the relevant resource.

## Supported resources

The provider manages Sylve virtual machines, FreeBSD jails, and OCI
containers:

- `sylve_vm`
- `sylve_jail`
- `sylve_container`

Container support includes create, refresh, specification updates, option
updates, import, and destroy through Sylve's asynchronous lifecycle API.

## Build and use

Install Go 1.24 or newer, make, and OpenTofu on the machine running OpenTofu.
Extract the source archive and run:

```sh
make test
make install
export SYLVE_ENDPOINT='https://sylve.home.arpa:8181'
# Supply SYLVE_TOKEN from your secret manager or CI environment.
# Alternatively, supply SYLVE_USERNAME and SYLVE_PASSWORD.
# For PAM login, set SYLVE_AUTH_TYPE=pam.
# For a private CA, set SYLVE_CA_FILE=/path/to/sylve-ca.pem.
# Plain HTTP or an untrusted HTTPS certificate requires SYLVE_INSECURE=true.
```

The default provider mirror is `~/.terraform.d/plugins`. If your CLI config
sets `provider_installation` explicitly, include that directory as a
filesystem mirror for `registry.opentofu.org/local/sylve` and exclude this
provider from direct installation. You can also configure `endpoint`, `token`,
`username`, `password`, `auth_type`, `ca_file`, and `insecure` in the provider
block. Provider authentication attributes take precedence over their
`SYLVE_*` environment variables; token and password are sensitive. Plain HTTP
requires `insecure = true`, and `insecure` cannot be combined with `ca_file`.

Copy the configuration you need from [the provisioning examples](examples/provision/main.tf)
or the [container example](examples/container/main.tf).
Set the pool, switch, available guest IDs, addresses, download UUIDs and
template IDs for your node. Set Terraform input variables in a tfvars file
or with the usual `TF_VAR_` environment variables. Then run `tofu init`,
`tofu plan` and `tofu apply`. When upgrading an existing configuration, update
its provider version to 0.3.0 and run `tofu init -upgrade`. Existing template
VM configurations can keep the same resource addresses and attributes.

## Read-only data sources

`sylve_node` provides typed node identity, version, capacity, and guest IDs.
Collection data sources expose canonical JSON in the sensitive `data_json`
attribute and can be decoded with `jsondecode`. They cover VMs, jails,
containers, clustering and backups, storage, networking and firewall, file
services, certificates, notifications, system devices, downloads, and
cloud-init templates. See [the data-source example](examples/data-sources/main.tf)
and [the inventory](docs/inventory.md) for the complete list.

Container-specific data sources include `sylve_container`,
`sylve_containers`, `sylve_container_ports`, `sylve_container_networks`,
`sylve_container_catalog`, and `sylve_container_registry_credentials`.

`sylve_api` is a GET-only escape hatch for parameterized and newly added API
paths. It accepts only an API-relative path and cannot change Sylve state. Its
`data_json` output is sensitive because arbitrary responses may contain private
configuration.

## Provisioning options

| Resource | Fresh guest | Template clone |
| --- | --- | --- |
| `sylve_vm` | Omit `template_id`. Set `disk_pool` and `disk_size_bytes` to create the boot disk. Set `iso_id` to a Sylve download UUID for installation media or a cloud-init image. | Set `template_id`. The VM inherits its cloned disks, NICs and hardware. Supply `disk_pool` and `disk_size_bytes` to create one additional data disk. |
| `sylve_jail` | Omit `template_id`. Set `pool` and either `base` (FreeBSD jail base download UUID) or `bootstrap_name` (a completed bootstrap on that pool). Sylve creates the ZFS root dataset. | Set `template_id`. Sylve clones the root dataset. Set `pool` to override the template pool. |
| `sylve_container` | Set `oc_id`, `name`, `pool`, `image`, and `os`. The default Sylve container network is used unless `network` is set. | Container templates are not exposed as a Terraform clone mode. Use an OCI image or Sylve catalog metadata. |

### Virtual machines

Create a fresh VM from a cloud-init image registered in Sylve's downloads:

```hcl
resource "sylve_vm" "web" {
  rid             = 301
  name            = "web-vm"
  iso_id          = "<Sylve cloud-image download UUID>"
  disk_pool       = "zroot"
  disk_size_bytes = 24 * 1024 * 1024 * 1024
  cores           = 2
  memory_bytes    = 2 * 1024 * 1024 * 1024
}
```

To clone a VM template instead, set `template_id` and omit `iso_id`. See
[`examples/provision/main.tf`](examples/provision/main.tf) for template cloning,
cloud-init networking, additional disks, and other provisioning options.

### FreeBSD jails

Create a fresh jail from a FreeBSD jail-base download registered in Sylve:

```hcl
resource "sylve_jail" "app" {
  ctid = 302
  name = "app-jail"
  pool = "zroot"
  base = "<Sylve jail-base download UUID>"

  root_quota_bytes = 8 * 1024 * 1024 * 1024
}
```

To clone a jail template instead, set `template_id`; the clone can inherit its
pool from the template. The [provisioning example](examples/provision/main.tf)
also shows static networking and fresh and cloned jail configurations.

### Containers

`sylve_container` manages the container API enabled in the targeted Sylve
build. It supports asynchronous create, spec update/recreation, option updates,
read, import, and asynchronous deletion. Configuration includes OCI image and
OS, command and entrypoint, environment, networking and published ports,
mounts, resource limits, restart policy, boot ordering, and catalog/stack
metadata. The `sylve_container` data source reads one container by OCID;
`sylve_containers` reads the collection.

Minimal container example:

```hcl
resource "sylve_container" "web" {
  oc_id = 301
  name  = "web"
  pool  = "zroot"
  image = "docker.io/library/nginx:latest"
  os    = "linux"

  ports = [{
    protocol       = "tcp"
    host_port      = 8080
    container_port = 80
  }]

  start_after_create = true
}
```

See [`examples/container/main.tf`](examples/container/main.tf) for environment
variables, mounts, resource limits, restart policy, boot ordering, and destroy
behavior.

Container start, stop, restart, kill, exec, terminal, image pull, and update
checks are operational actions rather than Terraform-managed state, so the
provider does not call them during refresh. Set `start_after_create = true` if
Sylve should start a newly created container. Environment values are sensitive
but are still stored in OpenTofu state; use an encrypted remote state backend.

VM disks default to ZFS zvols with VirtIO block emulation. Set
`disk_type = "raw"` for a raw disk on ZFS. Fresh VMs default to 2 GiB of RAM,
two CPU cores, UEFI, and a serial console. Set `memory_bytes` and `cores` to
override the defaults. The provider reports effective RAM and CPU topology
in `ram_bytes`, `cpu_sockets`, `cpu_cores` and `cpu_threads`.

Jails can set `root_quota_bytes` for a ZFS quota on the root dataset. The
provider reports its GUID in `root_dataset_guid`. Setting a quota requires
permission to edit ZFS filesystems.

### Networking

- VM static IPv4 uses a cloud-init network config matched to the guest's
  sole NIC by MAC. Set `ipv4_cidr` and optionally `ipv4_gateway`. For a fresh
  VM, also set `switch_name`, a new disk, and `iso_id` for a download
  registered by Sylve as a cloud-init image. The guest image must support
  cloud-init and version 2 network configuration. Template VMs inherit the
  switch and need a cloud-init-capable guest for address overrides.
- VM clones preserve template user-data unless you supply
  `cloud_init_user_data`. Static IPv4 replaces the template network config.
  Sylve rewrites the template cloud-init identity by default. User-data
  marked sensitive can still be present in OpenTofu state.
- Set `switch_name` on a fresh jail with either `dhcp = true` or a static
  `ipv4_cidr` and optional `ipv4_gateway`. On a jail clone, the same settings
  override a single inherited NIC. To configure networking on a clone with
  no NIC, provide a switch for the new NIC. With no overrides, Sylve retains
  the template NIC layout and DHCP settings. Sylve clears template static
  address objects when cloning.
- For VM DHCP, use a NIC connected to the intended switch and an image
  configured to request DHCP. DHCP leases come from the network's DHCP
  server. For static addressing, choose a unique address per guest.
  The provider does not allocate addresses from a pool or report discovered
  DHCP leases.

## Changes, import and destroy

Guest names can be changed in place. Creation inputs such as disk size,
static IP address, template and jail root quota trigger replacement when
changed through OpenTofu. Refresh tracks guest identity and reports a
missing guest. These creation settings are retained as provisioning inputs
in state and do not track storage or network changes made outside OpenTofu.

Import an existing guest with its current name and ID in configuration.
Omit creation inputs when importing to avoid planning a replacement.

```sh
tofu import sylve_vm.ol9 302
tofu import sylve_jail.app 304
tofu import sylve_container.web 301
```

VM deletion retains disks by default. Set `delete_volumes_on_destroy` for
eligible zvols and `delete_raw_disks_on_destroy` for eligible raw disks.
Jail deletion retains the root dataset unless `delete_root_on_destroy`
is true. Retained storage can block recreating the same RID or CTID.
Container deletion retains volumes unless `delete_volumes_on_destroy` is true.
Review the plan before replacing a guest and check Sylve for retained disks.
Stop guests through Sylve when required before destroying them.

If creation times out, check the guest and lifecycle task in Sylve before
retrying. If a follow-up storage or networking operation fails after
creation, the resource records the guest identity and OpenTofu can mark it
for replacement. Review any partial changes and retained storage before
applying the next plan. If a guest completed creation without being
recorded in state, import it by RID or CTID after checking its identity.
