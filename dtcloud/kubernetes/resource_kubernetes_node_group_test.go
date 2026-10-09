package kubernetes_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// nodeGroupConfig puts count groups on one cluster, named a, b, ...; group is
// spliced into each. Separate resources rather than count, so that each has an
// address an import step can name; Terraform still creates them in parallel.
func nodeGroupConfig(endpoint string, autoscaling bool, count int, group string) string {
	config := clusterConfig(endpoint, "v1.33.10", "  worker_count = 1")
	if autoscaling {
		config = clusterConfig(endpoint, "v1.33.10", "  autoscaling_enabled = true\n  worker_count = 1")
	}
	for i := 0; i < count; i++ {
		name := string(rune('a' + i))
		config += fmt.Sprintf(`
resource "dtcloud_kubernetes_node_group" %q {
  cluster_id = dtcloud_kubernetes_cluster.test.id
  name       = "pool-%s"
  flavor     = "medium"
%s
}
`, name, name, group)
	}
	return config
}

// TestOfflineDtcloudKubernetesNodeGroup_lifecycle adds two groups to one cluster
// in a single apply, resizes one and imports it. The platform takes a second
// change while one is running, so it is the cluster lock that keeps the two
// creates apart.
func TestOfflineDtcloudKubernetesNodeGroup_lifecycle(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: nodeGroupConfig(server.URL, false, 2, "  node_count = 1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "name", "pool-a"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.b", "name", "pool-b"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "flavor", "medium"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "node_count", "1"),
					noChangesWhileBusy(api),
					func(s *terraform.State) error {
						a := s.RootModule().Resources["dtcloud_kubernetes_node_group.a"].Primary
						b := s.RootModule().Resources["dtcloud_kubernetes_node_group.b"].Primary
						if a.ID == b.ID {
							return fmt.Errorf("both groups claim %s", a.ID)
						}
						return nil
					},
				),
			},
			{
				Config: nodeGroupConfig(server.URL, false, 2, "  node_count = 2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "node_count", "2"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.b", "node_count", "2"),
					noChangesWhileBusy(api),
				),
			},
			{
				ResourceName:            "dtcloud_kubernetes_node_group.a",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"labels"},
			},
			// Removing one group leaves the other and the cluster alone.
			{
				Config: nodeGroupConfig(server.URL, false, 1, "  node_count = 2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					noChangesWhileBusy(api),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						for _, c := range api.clusters {
							if len(c.groups) != 3 {
								return fmt.Errorf("want master, default worker and one group, have %d groups", len(c.groups))
							}
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudKubernetesNodeGroup_autoscaling moves a group between a fixed
// size and autoscaler bounds on a cluster that runs the autoscaler.
func TestOfflineDtcloudKubernetesNodeGroup_autoscaling(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	bounded := "  autoscaling {\n    min_count = 1\n    max_count = 3\n  }"

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: nodeGroupConfig(server.URL, true, 1, bounded),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "autoscaling.0.max_count", "3"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "node_count", "1"),
				),
			},
			{
				Config: nodeGroupConfig(server.URL, true, 1, "  node_count = 2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "autoscaling.#", "0"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "node_count", "2"),
					noChangesWhileBusy(api),
				),
			},
			{
				Config: nodeGroupConfig(server.URL, true, 1, bounded),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_node_group.a", "autoscaling.0.min_count", "1"),
					noChangesWhileBusy(api),
				),
			},
		},
	})
}

// TestOfflineDtcloudKubernetesNodeGroup_autoscalingNeedsTheAutoscaler: the API
// would refuse, but only after the request; the provider says why first.
func TestOfflineDtcloudKubernetesNodeGroup_autoscalingNeedsTheAutoscaler(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config:      nodeGroupConfig(server.URL, false, 1, "  autoscaling {\n    min_count = 1\n    max_count = 2\n  }"),
				ExpectError: regexp.MustCompile(`was created without autoscaling_enabled`),
			},
		},
	})
}
