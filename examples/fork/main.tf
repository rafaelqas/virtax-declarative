terraform {
  required_version = ">= 1.8"
  required_providers {
    virtax = {
      source  = "registry.terraform.io/virtax-declarative/virtax"
      version = "0.1.1"
    }
  }
}

variable "stack_id" {
  type = string
}

variable "image" {
  type = string
  # redis:7.4.12-alpine for every architecture, as Docker Hub served it on 2026-12-27.
  default = "docker.io/library/redis@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe"
}

variable "revision" {
  type    = string
  default = null
}

variable "extra_bytes" {
  type    = number
  default = 1073741824
}

provider "virtax" {
  stack_id = var.stack_id
  timeout  = "5m"
}

resource "virtax_network" "private" {
  resource_key = "private"
  name         = "fork-net"
  labels       = { purpose = "continuity" }
}

resource "virtax_disk" "base" {
  resource_key = "base"
  name         = "redis-base"
  image        = var.image
}

resource "virtax_machine" "source" {
  resource_key = "source"
  name         = "redis-source"
  disk_id      = virtax_disk.base.id
  network_id   = virtax_network.private.id
  cpus         = 1
  max_cpus     = 2
  memory_bytes = 1073741824
}

resource "virtax_point" "warm" {
  resource_key = "warm"
  name         = "redis-warm"
  machine_id   = virtax_machine.source.id
  revision     = var.revision
}

resource "virtax_disk" "clone" {
  resource_key = "clone"
  name         = "redis-clone"
  copy_from    = virtax_point.warm.disks["boot"]
}

resource "virtax_machine" "fork" {
  resource_key = "fork"
  name         = "redis-fork"
  point_id     = virtax_point.warm.id
  disk_id      = virtax_disk.clone.id
  network_id   = virtax_network.private.id
}

# A detached scratch disk exercises growth independently of both boot disks.
resource "virtax_disk" "scratch" {
  resource_key = "scratch"
  name         = "scratch"
  empty        = true
  size_bytes   = var.extra_bytes
}

output "source_id" {
  value = virtax_machine.source.id
}
output "fork_id" {
  value = virtax_machine.fork.id
}
output "network_id" {
  value = virtax_network.private.id
}
output "point_id" {
  value = virtax_point.warm.id
}
output "scratch_id" {
  value = virtax_disk.scratch.id
}
