Virtual machines
Create a fresh VM from a cloud-init image registered in Sylve's downloads:

resource "sylve_vm" "web" {
  rid             = 301
  name            = "web-vm"
  iso_id          = "<Sylve cloud-image download UUID>"
  disk_pool       = "zroot"
  disk_size_bytes = 24 * 1024 * 1024 * 1024
  cores           = 2
  memory_bytes    = 2 * 1024 * 1024 * 1024
}
To clone a VM template instead, set template_id and omit iso_id. See examples/provision/main.tf for template cloning, cloud-init networking, additional disks, and other provisioning options.

FreeBSD jails
Create a fresh jail from a FreeBSD jail-base download registered in Sylve:

resource "sylve_jail" "app" {
  ctid = 302
  name = "app-jail"
  pool = "zroot"
  base = "<Sylve jail-base download UUID>"

  root_quota_bytes = 8 * 1024 * 1024 * 1024
}
To clone a jail template instead, set template_id; the clone can inherit its pool from the template. The provisioning example also shows static networking and fresh and cloned jail configurations.

Containers
sylve_container manages the container API enabled in the targeted Sylve build. It supports asynchronous create, spec update/recreation, option updates, read, import, and asynchronous deletion. Configuration includes OCI image and OS, command and entrypoint, environment, networking and published ports, mounts, resource limits, restart policy, boot ordering, and catalog/stack metadata. The sylve_container data source reads one container by OCID; sylve_containers reads the collection.

Minimal container example:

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
See examples/container/main.tf for environment variables, mounts, resource limits, restart policy, boot ordering, and destroy behavior.

Container start, stop, restart, kill, exec, terminal, image pull, and update checks are operational actions rather than Terraform-managed state, so the provider does not call them during refresh. Set start_after_create = true if Sylve should start a newly created container. Environment values are sensitive but are still stored in OpenTofu state; use an encrypted remote state backend.

VM disks default to ZFS zvols with VirtIO block emulation. Set disk_type = "raw" for a raw disk on ZFS. Fresh VMs default to 2 GiB of RAM, two CPU cores, UEFI, and a serial console. Set memory_bytes and cores to override the defaults. The provider reports effective RAM and CPU topology in ram_bytes, cpu_sockets, cpu_cores and cpu_threads.

Jails can set root_quota_bytes for a ZFS quota on the root dataset. The provider reports its GUID in root_dataset_guid. Setting a quota requires permission to edit ZFS filesystems.

Networking
VM static IPv4 uses a cloud-init network config matched to the guest's sole NIC by MAC. Set ipv4_cidr and optionally ipv4_gateway. For a fresh VM, also set switch_name, a new disk, and iso_id for a download registered by Sylve as a cloud-init image. The guest image must support cloud-init and version 2 network configuration. Template VMs inherit the switch and need a cloud-init-capable guest for address overrides.
VM clones preserve template user-data unless you supply cloud_init_user_data. Static IPv4 replaces the template network config. Sylve rewrites the template cloud-init identity by default. User-data marked sensitive can still be present in OpenTofu state.
Set switch_name on a fresh jail with either dhcp = true or a static ipv4_cidr and optional ipv4_gateway. On a jail clone, the same settings override a single inherited NIC. To configure networking on a clone with no NIC, provide a switch for the new NIC. With no overrides, Sylve retains the template NIC layout and DHCP settings. Sylve clears template static address objects when cloning.
For VM DHCP, use a NIC connected to the intended switch and an image configured to request DHCP. DHCP leases come from the network's DHCP server. For static addressing, choose a unique address per guest. The provider does not allocate addresses from a pool or report discovered DHCP leases.
Changes, import and destroy
Guest names can be changed in place. Creation inputs such as disk size, static IP address, template and jail root quota trigger replacement when changed through OpenTofu. Refresh tracks guest identity and reports a missing guest. These creation settings are retained as provisioning inputs in state and do not track storage or network changes made outside OpenTofu.

Import an existing guest with its current name and ID in configuration. Omit creation inputs when importing to avoid planning a replacement.

tofu import sylve_vm.ol9 302
tofu import sylve_jail.app 304
tofu import sylve_container.web 301
VM deletion retains disks by default. Set delete_volumes_on_destroy for eligible zvols and delete_raw_disks_on_destroy for eligible raw disks. Jail deletion retains the root dataset unless delete_root_on_destroy is true. Retained storage can block recreating the same RID or CTID. Container deletion retains volumes unless delete_volumes_on_destroy is true. Review the plan before replacing a guest and check Sylve for retained disks. Stop guests through Sylve when required before destroying them.

If creation times out, check the guest and lifecycle task in Sylve before retrying. If a follow-up storage or networking operation fails after creation, the resource records the guest identity and OpenTofu can mark it for replacement. Review any partial changes and retained storage before applying the next plan. If a guest completed creation without being recorded in state, import it by RID or CTID after checking its identity.
