package kubernetes_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// versionPattern is the shape of a Kubernetes version in the catalogue.
var versionPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// TestAccDtcloudKubernetes_serial runs the cluster tests one at a time. A cluster
// takes tens of minutes to build and runs several machines, so the suite builds
// as few as it can: one cluster carries the whole lifecycle, node groups
// included, and a second one is spent on being deleted outside Terraform.
func TestAccDtcloudKubernetes_serial(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping long-running tests in short mode")
	}
	t.Parallel()

	acctest.RunSerialTests(t, map[string]func(t *testing.T){
		"Cluster_lifecycle":  testAccDtcloudKubernetesCluster_lifecycle,
		"Cluster_disappears": testAccDtcloudKubernetesCluster_disappears,
	})
}

// clusterImportIgnore lists what a cluster's API does not report back, so an
// import cannot recover it: the external network and the kubeconfig, which is
// issued once, when the cluster is created.
var clusterImportIgnore = []string{"external_network_id", "kubeconfig"}

// testAccDtcloudKubernetesCluster_lifecycle builds a cluster and reads it back
// through every Kubernetes data source; imports it; grows the default worker
// group in place; adds a second node group, grows that and imports it; and
// finally deletes the node group outside Terraform, which the next plan has to
// rebuild without touching the cluster.
func testAccDtcloudKubernetesCluster_lifecycle(t *testing.T) {
	k := newTestAccK8s(t)
	clusterName := "dtcloud_kubernetes_cluster.test"
	groupName := "dtcloud_kubernetes_node_group.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckKubernetesDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudKubernetesConfig(k, 1, 0) + testAccDtcloudKubernetesConfig_dataSources,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(clusterName, testAccKubernetesClusterExists),
					resource.TestCheckResourceAttr(clusterName, "name", k.name),
					resource.TestCheckResourceAttrPair(clusterName, "kubernetes_version", "data.dtcloud_kubernetes_versions.available", "latest_version"),
					resource.TestCheckResourceAttrPair(clusterName, "key_name", "dtcloud_ssh_key.test", "name"),
					resource.TestCheckResourceAttrPair(clusterName, "network_id", "dtcloud_network.test", "id"),
					resource.TestCheckResourceAttr(clusterName, "status", "CREATE_COMPLETE"),
					resource.TestCheckResourceAttr(clusterName, "master_count", "1"),
					resource.TestCheckResourceAttr(clusterName, "high_availability", "false"),
					resource.TestCheckResourceAttr(clusterName, "master_flavor", k.masterFlavor),
					resource.TestCheckResourceAttr(clusterName, "worker_flavor", k.workerFlavor),
					resource.TestCheckResourceAttr(clusterName, "worker_count", "1"),
					resource.TestCheckResourceAttr(clusterName, "storage_policy", k.policy),
					resource.TestCheckResourceAttr(clusterName, "container_volume_size", "5"),
					resource.TestCheckResourceAttrSet(clusterName, "boot_volume_size"),
					resource.TestCheckResourceAttrSet(clusterName, "worker_node_group_id"),
					resource.TestCheckResourceAttrSet(clusterName, "kubeconfig.host"),
					resource.TestCheckResourceAttr(clusterName, "project_id", acctest.TestProjectID()),

					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_cluster.by_id", "name", clusterName, "name"),
					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_cluster.by_id", "status", clusterName, "status"),
					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_cluster.by_id", "kubernetes_version", clusterName, "kubernetes_version"),
					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_cluster.by_id", "master_count", clusterName, "master_count"),
					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_cluster.by_id", "storage_policy", clusterName, "storage_policy"),
					resource.TestCheckTypeSetElemNestedAttrs("data.dtcloud_kubernetes_cluster.by_id", "node_groups.*", map[string]string{
						"is_default": "true",
						"node_count": "1",
					}),
					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_cluster.by_name", "id", clusterName, "id"),
					resource.TestCheckTypeSetElemAttrPair("data.dtcloud_kubernetes_clusters.all", "clusters.*.id", clusterName, "id"),
					resource.TestCheckResourceAttrPair("data.dtcloud_kubernetes_kubeconfig.admin", "host", clusterName, "kubeconfig.host"),
					resource.TestCheckResourceAttrSet("data.dtcloud_kubernetes_kubeconfig.admin", "cluster_ca_certificate"),
					resource.TestCheckResourceAttrSet("data.dtcloud_kubernetes_kubeconfig.admin", "raw_config"),
				),
			},
			{
				ResourceName:            clusterName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: clusterImportIgnore,
			},
			{
				Config: testAccDtcloudKubernetesConfig(k, 2, 0),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(clusterName, "worker_count", "2"),
			},
			{
				Config: testAccDtcloudKubernetesConfig(k, 2, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterName, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(groupName, plancheck.ResourceActionCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(groupName, testAccKubernetesNodeGroupExists),
					resource.TestCheckResourceAttrPair(groupName, "cluster_id", clusterName, "id"),
					resource.TestCheckResourceAttr(groupName, "name", k.name+"-extra"),
					resource.TestCheckResourceAttr(groupName, "flavor", k.workerFlavor),
					resource.TestCheckResourceAttr(groupName, "node_count", "1"),
					resource.TestCheckResourceAttrSet(groupName, "node_group_id"),
				),
			},
			{
				Config: testAccDtcloudKubernetesConfig(k, 2, 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterName, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(groupName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(groupName, "node_count", "2"),
			},
			{
				ResourceName:      groupName,
				ImportState:       true,
				ImportStateVerify: true,
				// Labels are never reported back.
				ImportStateVerifyIgnore: []string{"labels"},
			},
			{
				Config: testAccDtcloudKubernetesConfig(k, 2, 2),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(groupName, testAccKubernetesNodeGroupExists),
					acctest.CheckResourceDisappears("dtcloud_kubernetes_node_group", groupName),
				),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterName, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(groupName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

func testAccDtcloudKubernetesCluster_disappears(t *testing.T) {
	k := newTestAccK8s(t)
	clusterName := "dtcloud_kubernetes_cluster.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckKubernetesDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudKubernetesConfig(k, 1, 0),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(clusterName, testAccKubernetesClusterExists),
					acctest.CheckResourceDisappears("dtcloud_kubernetes_cluster", clusterName),
				),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(clusterName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// testAccKubernetesClusterExists follows the resource's Read: a 404 and an
// answer without an id both mean the cluster is gone.
func testAccKubernetesClusterExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.Kubernetes.GetDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.Overview.Details.ID != "", nil
}

// testAccKubernetesNodeGroupExists follows the node group's Read: the group has
// to be among its cluster's worker groups, and a cluster that is gone takes its
// groups with it.
func testAccKubernetesNodeGroupExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	clusterID, groupID, ok := strings.Cut(rs.Primary.ID, ":")
	if !ok {
		return false, fmt.Errorf("unexpected node group id %q", rs.Primary.ID)
	}
	groups, _, err := client.Kubernetes.GetNodeGroups(ctx, clusterID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, g := range groups.Groups.Workers {
		if g.UUID == groupID {
			return true, nil
		}
	}
	return false, nil
}

var testAccCheckKubernetesDestroy = resource.ComposeTestCheckFunc(
	acctest.CheckDestroy("dtcloud_kubernetes_node_group", testAccKubernetesNodeGroupExists),
	acctest.CheckDestroy("dtcloud_kubernetes_cluster", testAccKubernetesClusterExists),
)

// testAccK8s is what every cluster test needs from the environment.
type testAccK8s struct {
	name              string
	publicKey         string
	externalNetworkID string
	masterFlavor      string
	workerFlavor      string
	policy            string
}

func newTestAccK8s(t *testing.T) testAccK8s {
	master, worker := acctest.KubernetesFlavors(t)
	return testAccK8s{
		name:              acctest.RandomName("k8s"),
		publicKey:         acctest.RandSSHPublicKey(t),
		externalNetworkID: acctest.ExternalNetworkID(t),
		masterFlavor:      master,
		workerFlavor:      worker,
		policy:            acctest.StoragePolicy(t),
	}
}

// testAccDtcloudKubernetesConfig builds a cluster with `workers` nodes in its
// default group and, when groupNodes is above zero, a second node group of that
// size. The nodes pull their images from the internet, so their network
// gets a router to the external network and a DNS server; the version is the
// latest the platform offers.
func testAccDtcloudKubernetesConfig(k testAccK8s, workers, groupNodes int) string {
	config := fmt.Sprintf(`
data "dtcloud_kubernetes_versions" "available" {}

resource "dtcloud_ssh_key" "test" {
  name       = %[1]q
  public_key = %[2]q
}

resource "dtcloud_network" "test" {
  name            = %[1]q
  cidr            = "10.95.0.0/24"
  dns_nameservers = ["8.8.8.8"]
}

resource "dtcloud_router" "test" {
  name                = %[1]q
  external_network_id = %[3]q
}

resource "dtcloud_router_interface" "test" {
  router_id  = dtcloud_router.test.id
  network_id = dtcloud_network.test.id
}

resource "dtcloud_kubernetes_cluster" "test" {
  name                = %[1]q
  kubernetes_version  = data.dtcloud_kubernetes_versions.available.latest_version
  key_name            = dtcloud_ssh_key.test.name
  network_id          = dtcloud_network.test.id
  external_network_id = %[3]q

  master_flavor         = %[4]q
  worker_flavor         = %[5]q
  worker_count          = %[6]d
  storage_policy        = %[7]q
  container_volume_size = 5

  depends_on = [dtcloud_router_interface.test]
}
`, k.name, k.publicKey, k.externalNetworkID, k.masterFlavor, k.workerFlavor, workers, k.policy)

	if groupNodes > 0 {
		config += fmt.Sprintf(`
resource "dtcloud_kubernetes_node_group" "test" {
  cluster_id = dtcloud_kubernetes_cluster.test.id
  name       = "%[1]s-extra"
  flavor     = %[2]q
  node_count = %[3]d
}
`, k.name, k.workerFlavor, groupNodes)
	}
	return config
}

const testAccDtcloudKubernetesConfig_dataSources = `
data "dtcloud_kubernetes_cluster" "by_id" {
  id = dtcloud_kubernetes_cluster.test.id
}

data "dtcloud_kubernetes_cluster" "by_name" {
  name = dtcloud_kubernetes_cluster.test.name
}

data "dtcloud_kubernetes_clusters" "all" {
  depends_on = [dtcloud_kubernetes_cluster.test]
}

data "dtcloud_kubernetes_kubeconfig" "admin" {
  cluster_id = dtcloud_kubernetes_cluster.test.id
}
`
