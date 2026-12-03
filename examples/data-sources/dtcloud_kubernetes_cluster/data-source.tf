data "dtcloud_kubernetes_cluster" "apps" {
  name = "apps"
}

output "worker_groups" {
  value = [for g in data.dtcloud_kubernetes_cluster.apps.node_groups : "${g.name}: ${g.node_count} x ${g.flavor}"]
}
