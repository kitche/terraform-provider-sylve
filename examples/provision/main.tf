terraform {
  required_providers {
    sylve = {
      source  = "registry.opentofu.org/local/sylve"
      version = "0.2.0"
    }
  }
}

provider "sylve" {}

variable "pool" {
  type    = string
  default = "tank"
}

variable "switch_name" {
  type    = string
  default = "lan"
}

variable "vm_cloud_image_id" {
  type = string
}

variable "jail_base_id" {
  type = string
}

variable "jail_template_id" {
  type = number
}

resource "sylve_vm" "fresh" {
  rid             = 301
  name            = "ol9-fresh"
  iso_id          = var.vm_cloud_image_id
  cores           = 2
  memory_bytes    = 2 * 1024 * 1024 * 1024
  disk_pool       = var.pool
  disk_size_bytes = 24 * 1024 * 1024 * 1024
  switch_name     = var.switch_name
  ipv4_cidr       = "10.0.0.51/24"
  ipv4_gateway    = "10.0.0.1"
}

resource "sylve_vm" "cloned" {
  rid             = 302
  name            = "ol9-test"
  template_id     = 4
  disk_pool       = var.pool
  disk_size_bytes = 8 * 1024 * 1024 * 1024
  ipv4_cidr       = "10.0.0.52/24"
  ipv4_gateway    = "10.0.0.1"
}

resource "sylve_jail" "fresh" {
  ctid             = 303
  name             = "app-fresh"
  base             = var.jail_base_id
  pool             = var.pool
  switch_name      = var.switch_name
  ipv4_cidr        = "10.0.0.53/24"
  ipv4_gateway     = "10.0.0.1"
  root_quota_bytes = 8 * 1024 * 1024 * 1024
}

resource "sylve_jail" "cloned" {
  ctid             = 304
  name             = "app-cloned"
  template_id      = var.jail_template_id
  pool             = var.pool
  ipv4_cidr        = "10.0.0.54/24"
  ipv4_gateway     = "10.0.0.1"
  root_quota_bytes = 8 * 1024 * 1024 * 1024
}
