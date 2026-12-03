terraform {
  required_providers {
    dtcloud = {
      source  = "dtcloudnow/dtcloud"
      version = "~> 26.0.0"
    }
  }
}

# Terraform prompts for variables without a value. Keep the values in an
# uncommitted terraform.tfvars or use the DTCLOUD_* environment variables.
variable "dtcloud_access_key" {
  type = string
}

variable "dtcloud_secret_key" {
  type      = string
  sensitive = true
}

variable "dtcloud_region_id" {
  type = string
}

# Production. Change it to work in another environment; left out of the
# provider block, api_endpoint is production too.
variable "dtcloud_api_url" {
  type    = string
  default = "https://console.dt.net.tr/api/v1"
}

# Required when the key reaches more than one project in the region. It
# belongs to this configuration (or a .tfvars file per project), never to the
# machine's configuration file.
variable "dtcloud_project_id" {
  type    = string
  default = null
}

provider "dtcloud" {
  access_key   = var.dtcloud_access_key
  secret_key   = var.dtcloud_secret_key
  region_id    = var.dtcloud_region_id
  api_endpoint = var.dtcloud_api_url
  project_id   = var.dtcloud_project_id
}
