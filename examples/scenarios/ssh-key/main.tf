terraform {
  required_providers {
    dtcloud = {
      source = "dtcloudnow/dtcloud"
    }
  }
}

# Credentials, region and endpoint come from the environment, or from running
# `terraform-provider-dtcloud configure` once:
#   export DTCLOUD_ACCESS_KEY=...
#   export DTCLOUD_SECRET_KEY=...
#   export DTCLOUD_API_URL=https://console.dt.net.tr/api/v1   # production; change it for another environment
#   export DTCLOUD_REGION_ID=<region id>
#
# project_id is required when the key reaches more than one project in the
# region; the provider's error lists them.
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
