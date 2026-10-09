# Larger nodes for batch work, sized by the autoscaler. The cluster has to be
# created with autoscaling_enabled = true for this.
resource "dtcloud_kubernetes_node_group" "batch" {
  cluster_id = dtcloud_kubernetes_cluster.apps.id
  name       = "batch"
  flavor     = "xlarge"

  autoscaling {
    min_count = 1
    max_count = 5
  }

  labels = {
    workload = "batch"
  }
}

# A fixed number of nodes.
resource "dtcloud_kubernetes_node_group" "ingress" {
  cluster_id = dtcloud_kubernetes_cluster.apps.id
  name       = "ingress"
  flavor     = "medium"
  node_count = 2
}
