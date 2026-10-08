data "dtcloud_kubernetes_clusters" "all" {}

output "clusters" {
  value = [for c in data.dtcloud_kubernetes_clusters.all.clusters : "${c.name}  ${c.kubernetes_version}  ${c.status}"]
}
