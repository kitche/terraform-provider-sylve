terraform {
  required_providers {
    sylve = {
      source  = "registry.opentofu.org/local/sylve"
      version = "0.2.0"
    }
  }
}

provider "sylve" {}

resource "sylve_vm" "ol9" {
  rid                         = 112 
  name                        = "ol9-test"
  template_id                 = 1 
  rewrite_cloud_init_identity = true
}

output "vm_rid" {
  value = sylve_vm.ol9.rid
}
