package kubernetes_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestOfflineDtcloudKubernetesDataSources reads back a cluster through every data
// source: by id and by name, in the list, and its credentials.
func TestOfflineDtcloudKubernetesDataSources(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := clusterConfig(server.URL, "v1.33.10", "  worker_count = 2") + `
data "dtcloud_kubernetes_versions" "all" {}

data "dtcloud_kubernetes_cluster" "by_name" {
  name = dtcloud_kubernetes_cluster.test.name
}

data "dtcloud_kubernetes_cluster" "by_id" {
  id = dtcloud_kubernetes_cluster.test.id
}

data "dtcloud_kubernetes_clusters" "all" {
  depends_on = [dtcloud_kubernetes_cluster.test]
}

data "dtcloud_kubernetes_kubeconfig" "admin" {
  cluster_id = dtcloud_kubernetes_cluster.test.id
}
`

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_versions.all", "latest_version", "v1.34.6"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_versions.all", "versions.#", "2"),

					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_cluster.by_name", "id", "dtcloud_kubernetes_cluster.test", "id"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_cluster.by_name", "network", "k8s-net: 10.95.0.0/24"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_cluster.by_id", "master_flavor", "medium"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_cluster.by_id", "storage_policy", "default"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_cluster.by_id", "node_groups.#", "1"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_cluster.by_id", "node_groups.0.node_count", "2"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_cluster.by_id", "node_groups.0.is_default", "true"),

					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_clusters.all", "clusters.#", "1"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_clusters.all", "clusters.0.status", "CREATE_COMPLETE"),

					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_kubeconfig.admin", "host", "https://10.95.0.124:6443"),
					resource.TestCheckResourceAttr("data.dtcloud_kubernetes_kubeconfig.admin", "cluster_ca_certificate", fakeCA),
					resource.TestCheckResourceAttrSet("data.dtcloud_kubernetes_kubeconfig.admin", "raw_config"),
				),
			},
		},
	})
}

// TestOfflineDtcloudKubernetesCluster_policyNameWithComma: the details report the
// volume as "10 GB, <policy>", and a policy name may itself contain ", ".
func TestOfflineDtcloudKubernetesCluster_policyNameWithComma(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := strings.Replace(clusterConfig(server.URL, "v1.33.10", "  worker_count = 1"),
		`storage_policy        = "default"`, `storage_policy        = "SSD, replicated"`, 1)
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "storage_policy", "SSD, replicated"),
			},
		},
	})
}
