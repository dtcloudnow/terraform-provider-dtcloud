# The nodes need a virtual network with a router to the public network: they
# pull their images from the internet.
resource "dtcloud_kubernetes_cluster" "apps" {
  name               = "apps"
  kubernetes_version = "v1.33.10"
  key_name           = dtcloud_ssh_key.deploy.name

  network_id          = dtcloud_network.app.id
  external_network_id = var.external_network_id
  # Without it the Kubernetes API is reachable only from inside the network.
  floating_ip_enabled         = true
  worker_floating_ip_disabled = true

  master_flavor         = "medium"
  storage_policy        = data.dtcloud_storage_policies.available.policies[0].name
  container_volume_size = 20

  # The default worker group: a fixed size here, or worker_autoscaling.
  worker_flavor = "medium"
  worker_count  = 2
}

# The credentials feed the Kubernetes and Helm providers directly.
provider "kubernetes" {
  host                   = dtcloud_kubernetes_cluster.apps.kubeconfig.host
  cluster_ca_certificate = dtcloud_kubernetes_cluster.apps.kubeconfig.cluster_ca_certificate
  client_certificate     = dtcloud_kubernetes_cluster.apps.kubeconfig.client_certificate
  client_key             = dtcloud_kubernetes_cluster.apps.kubeconfig.client_key
}
