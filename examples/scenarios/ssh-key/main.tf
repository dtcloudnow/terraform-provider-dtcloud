terraform {
  required_providers {
    dtcloud = {
      source = "dtcloudnow/dtcloud"
    }
  }
}

# Credentials and region are best supplied via environment variables so they
# never end up in committed HCL:
#   export DTCLOUD_ACCESS_KEY=...
#   export DTCLOUD_SECRET_KEY=...
#   export DTCLOUD_API_URL=<your DT Cloud API base URL, ending in /api/v1>
#   export DTCLOUD_REGION_ID=<region/server id>
# Required when the key reaches more than one project in the region; the
# provider's error lists them. Pass it with -var or in terraform.tfvars.
variable "project_id" {
  type    = string
  default = null
}

provider "dtcloud" {
  project_id = var.project_id
}

resource "dtcloud_ssh_key" "default" {
  name       = "terraform-example"
  public_key = file("~/.ssh/id_rsa.pub")
}

# Look the same key back up by name.
data "dtcloud_ssh_key" "lookup" {
  name = dtcloud_ssh_key.default.name
}

output "fingerprint" {
  value = data.dtcloud_ssh_key.lookup.fingerprint
}

output "id" {
  value = dtcloud_ssh_key.default.id
}
