terraform {
  required_providers {
    sylve = {
      source  = "registry.opentofu.org/local/sylve"
      version = "0.3.0"
    }
  }
}

provider "sylve" {
  # Prefer SYLVE_ENDPOINT and SYLVE_TOKEN (or username/password) in the
  # environment. Plain HTTP additionally requires insecure = true or
  # SYLVE_INSECURE=true.
}

data "sylve_node" "current" {}

data "sylve_vms" "all" {}
data "sylve_jails" "all" {}
data "sylve_network_switches" "all" {}
data "sylve_zfs_pools" "all" {}
data "sylve_zfs_datasets" "all" {}

# Parameterized discovery remains GET-only.
data "sylve_api" "jail_bootstraps" {
  path = "/jail/bootstraps?pool=zroot"
}

output "sylve_version" {
  value = data.sylve_node.current.sylve_version
}

output "vm_count" {
  value     = length(jsondecode(data.sylve_vms.all.data_json))
  sensitive = true
}
