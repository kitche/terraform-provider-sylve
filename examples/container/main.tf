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
  # environment. Plain HTTP additionally requires SYLVE_INSECURE=true.
}

variable "pool" {
  description = "ZFS pool used for container images and volumes"
  type        = string
}

resource "sylve_container" "web" {
  oc_id = 301
  name  = "web"
  title = "Example web service"
  pool  = var.pool
  image = "docker.io/library/nginx:latest"
  os    = "linux"

  restart       = "always"
  start_at_boot = true
  cores         = 2
  memory_bytes  = 536870912

  ports = [{
    protocol       = "tcp"
    host_port      = 8080
    container_port = 80
  }]

  # Volumes are retained by default when this resource is destroyed.
  delete_volumes_on_destroy = false
}

# A typed read of the managed container. Use sylve_containers for the complete
# collection or sylve_api for other safe GET-only container endpoints.
data "sylve_container" "web" {
  oc_id = sylve_container.web.oc_id
}

output "container_state" {
  value = data.sylve_container.web.state
}
