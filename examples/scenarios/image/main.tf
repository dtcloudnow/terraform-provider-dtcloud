terraform {
  required_providers {
    dtcloud = {
      source = "dtcloudnow/dtcloud"
    }
  }
}

# Credentials, region and endpoint come from the environment. `api_endpoint` is
# required: the provider will not guess which environment to build in.
#   export DTCLOUD_ACCESS_KEY=...
#   export DTCLOUD_SECRET_KEY=...
#   export DTCLOUD_API_URL=<your DT Cloud API base URL, ending in /api/v1>
#   export DTCLOUD_REGION_ID=<region/server id>
#
# Or run `terraform-provider-dtcloud configure` once and drop them all.
# Required when the key reaches more than one project in the region; the
# provider's error lists them. Pass it with -var or in terraform.tfvars.
variable "project_id" {
  type    = string
  default = null
}

provider "dtcloud" {
  project_id = var.project_id
}

variable "base_image" {
  type        = string
  description = "Name of a public image to start from."
  default     = "Debian-12-Cloudimage-NEW.qcow2"
}

variable "os_distro" {
  type        = string
  description = "Distribution the new images carry. Validated by the platform, not the provider, and the names carry a version: ubuntu22.04, debian12, win2k19."
  default     = "debian12"
}

data "dtcloud_images" "base" {
  name = var.base_image
}

data "dtcloud_storage_policies" "default" {
  name = "default"
}

# A volume built from the public image: the disk both images are taken from.
resource "dtcloud_volume" "golden" {
  name           = "terraform-image-golden"
  size           = 10
  storage_policy = data.dtcloud_storage_policies.default.policies[0].name
  image_id       = data.dtcloud_images.base.images[0].id
}

# An image captured from the volume.
resource "dtcloud_image" "from_volume" {
  name             = "terraform-image-from-volume"
  source_volume_id = dtcloud_volume.golden.id
  disk_format      = "qcow2"
  os_distro        = var.os_distro
  visibility       = "private"
}

# The same disk, frozen in a snapshot, and an image built from that. The
# platform chooses the format and makes it private; the visibility below is
# applied afterwards.
resource "dtcloud_snapshot" "golden" {
  name      = "terraform-image-golden"
  volume_id = dtcloud_volume.golden.id
}

resource "dtcloud_image" "from_snapshot" {
  name               = "terraform-image-from-snapshot"
  source_snapshot_id = dtcloud_snapshot.golden.id
  os_distro          = var.os_distro
  visibility         = "shared"
}

# Every image this project can see, narrowed to the ones that can be built from.
data "dtcloud_images" "usable" {
  status     = "active"
  depends_on = [dtcloud_image.from_volume, dtcloud_image.from_snapshot]
}

output "image_ids" {
  description = "IDs of the two images, for block_device.uuid on dtcloud_vm."
  value = {
    from_volume   = dtcloud_image.from_volume.id
    from_snapshot = dtcloud_image.from_snapshot.id
  }
}

output "usable_image_names" {
  description = "Names of every image in this project that is ready to build from."
  value       = [for i in data.dtcloud_images.usable.images : i.name]
}
