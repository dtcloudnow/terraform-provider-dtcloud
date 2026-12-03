# For a cluster managed elsewhere. Every read issues a new certificate.
data "dtcloud_kubernetes_kubeconfig" "apps" {
  cluster_id = var.cluster_id
}

provider "helm" {
  kubernetes {
    host                   = data.dtcloud_kubernetes_kubeconfig.apps.host
    cluster_ca_certificate = data.dtcloud_kubernetes_kubeconfig.apps.cluster_ca_certificate
    client_certificate     = data.dtcloud_kubernetes_kubeconfig.apps.client_certificate
    client_key             = data.dtcloud_kubernetes_kubeconfig.apps.client_key
  }
}
