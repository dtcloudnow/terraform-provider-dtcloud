data "dtcloud_kubernetes_versions" "available" {}

output "kubernetes_versions" {
  value = [for v in data.dtcloud_kubernetes_versions.available.versions : v.version]
}
