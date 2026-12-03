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

# Nothing on the platform flags which network is the public one; an existing
# router names it, as external_network in `dtcloud_routers`.
variable "external_network_id" {
  type        = string
  description = "ID of the public network: the router's gateway and the cluster's floating IPs."
}

variable "public_key" {
  type        = string
  description = "SSH public key installed on every node, e.g. file(\"~/.ssh/id_ed25519.pub\")."
}

variable "kubernetes_version" {
  type        = string
  description = "Version to build with; `terraform output kubernetes_versions` lists them. Changing it later builds a new cluster: the platform does not upgrade one."
  default     = "v1.33.10"
}

data "dtcloud_kubernetes_versions" "available" {}

resource "dtcloud_ssh_key" "nodes" {
  name       = "k8s-nodes"
  public_key = var.public_key
}

# The nodes pull their images from the internet, so the network needs a way out.
resource "dtcloud_network" "k8s" {
  name            = "k8s"
  cidr            = "10.95.0.0/24"
  dns_nameservers = ["8.8.8.8"]
}

resource "dtcloud_router" "k8s" {
  name                = "k8s"
  external_network_id = var.external_network_id
}

resource "dtcloud_router_interface" "k8s" {
  router_id  = dtcloud_router.k8s.id
  network_id = dtcloud_network.k8s.id
}

# The storage policies this project can create disks on.
data "dtcloud_storage_policies" "available" {}

resource "dtcloud_kubernetes_cluster" "apps" {
  name               = "apps"
  kubernetes_version = var.kubernetes_version
  key_name           = dtcloud_ssh_key.nodes.name

  network_id          = dtcloud_network.k8s.id
  external_network_id = var.external_network_id
  # One public address, on the control plane: enough to reach the API.
  floating_ip_enabled         = true
  worker_floating_ip_disabled = true

  master_flavor         = "medium"
  storage_policy        = data.dtcloud_storage_policies.available.names[0]
  container_volume_size = 10

  # The autoscaler is installed now or never; it costs nothing until a group
  # uses it.
  autoscaling_enabled = true
  worker_flavor       = "small"
  worker_count        = 1

  depends_on = [dtcloud_router_interface.k8s]
}

# A second group that grows with demand.
resource "dtcloud_kubernetes_node_group" "burst" {
  cluster_id = dtcloud_kubernetes_cluster.apps.id
  name       = "burst"
  flavor     = "small"

  autoscaling {
    min_count = 1
    max_count = 3
  }
}

output "kubernetes_versions" {
  value = [for v in data.dtcloud_kubernetes_versions.available.versions : v.version]
}

# The address is no secret, but it lives in the sensitive kubeconfig map.
output "api_address" {
  value = nonsensitive(dtcloud_kubernetes_cluster.apps.kubeconfig.host)
}

# `terraform output -raw kubeconfig > kubeconfig.yaml` for kubectl.
output "kubeconfig" {
  value     = dtcloud_kubernetes_cluster.apps.kubeconfig.raw_config
  sensitive = true
}
