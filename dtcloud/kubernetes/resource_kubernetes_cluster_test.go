package kubernetes_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// clusterConfig builds a cluster with the given version and the default
// worker group's settings spliced in as HCL.
func clusterConfig(endpoint, version, workers string) string {
	return acctest.ProviderConfig(endpoint) + fmt.Sprintf(`
resource "dtcloud_kubernetes_cluster" "test" {
  name                  = "tf-acc-k8s"
  kubernetes_version    = %q
  key_name              = "deploy"
  network_id            = %q
  external_network_id   = %q
  master_flavor         = "medium"
  worker_flavor         = "small"
  storage_policy        = "default"
  container_volume_size = 10
%s
}
`, version, fakeNetworkID, fakeExternalID, workers)
}

// noChangesWhileBusy asserts the provider never sent a change while another
// was running -- the platform would have taken it.
func noChangesWhileBusy(api *fakeKubernetesAPI) resource.TestCheckFunc {
	return func(*terraform.State) error {
		api.mu.Lock()
		defer api.mu.Unlock()
		if len(api.changesWhileBusy) > 0 {
			return fmt.Errorf("changes sent while the cluster was busy: %s", strings.Join(api.changesWhileBusy, "; "))
		}
		return nil
	}
}

func clustersGone(api *fakeKubernetesAPI) resource.TestCheckFunc {
	return func(*terraform.State) error {
		api.mu.Lock()
		defer api.mu.Unlock()
		for id, c := range api.clusters {
			if !c.deleted {
				return fmt.Errorf("cluster %s still exists after destroy", id)
			}
		}
		return nil
	}
}

// TestOfflineDtcloudKubernetesCluster_lifecycle drives create → re-plan → resize
// → import → a version change, which builds a new cluster → destroy.
func TestOfflineDtcloudKubernetesCluster_lifecycle(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: clusterConfig(server.URL, "v1.33.10", "  worker_count = 1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "status", "CREATE_COMPLETE"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "kubernetes_version", "v1.33.10"),
					// Resolved from the network, since it was not given.
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "subnet_id", fakeSubnetID),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "master_count", "1"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "boot_volume_size", "20"),
					resource.TestCheckResourceAttrSet("dtcloud_kubernetes_cluster.test", "worker_node_group_id"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "kubeconfig.host", "https://10.95.0.124:6443"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "kubeconfig.cluster_ca_certificate", fakeCA),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "kubeconfig.client_key", fakeClientKey),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.lastCreate["networkSubnetId"] != fakeSubnetID {
							return fmt.Errorf("networkSubnetId = %v, want the network's subnet", api.lastCreate["networkSubnetId"])
						}
						if _, sent := api.lastCreate["maxNodeCount"]; sent {
							return fmt.Errorf("maxNodeCount sent for a cluster without autoscaling")
						}
						return nil
					},
				),
			},
			{
				Config: clusterConfig(server.URL, "v1.33.10", "  worker_count = 3"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_count", "3"),
					noChangesWhileBusy(api),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.creates != 1 {
							return fmt.Errorf("the cluster was rebuilt to resize it")
						}
						// A cluster without the autoscaler is sent no autoScaling flag.
						if _, sent := api.lastGroupUpdate["autoScaling"]; sent {
							return fmt.Errorf("autoScaling sent to a cluster without the autoscaler: %v", api.lastGroupUpdate)
						}
						return nil
					},
				),
			},
			{
				ResourceName:      "dtcloud_kubernetes_cluster.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Never reported back, and not inferable without a floating IP;
				// kubeconfig is issued anew for the import.
				ImportStateVerifyIgnore: []string{"external_network_id", "kubeconfig"},
			},
			// No upgrade is offered: another version is another cluster.
			{
				Config: clusterConfig(server.URL, "v1.34.6", "  worker_count = 3"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "kubernetes_version", "v1.34.6"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						live := 0
						for _, c := range api.clusters {
							if !c.deleted {
								live++
							}
						}
						if api.creates != 2 || live != 1 {
							return fmt.Errorf("want the cluster replaced: %d creates, %d clusters left", api.creates, live)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudKubernetesCluster_importInfersFloatingIP: the API address
// of a control plane node reveals the floating IP setting and the public
// network, so only the kubeconfig may differ after import.
func TestOfflineDtcloudKubernetesCluster_importInfersFloatingIP(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: clusterConfig(server.URL, "v1.33.10", "  worker_count = 1\n  floating_ip_enabled = true\n  worker_floating_ip_disabled = true"),
				Check:  resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "kubeconfig.host", "https://203.0.113.14:6443"),
			},
			{
				ResourceName:            "dtcloud_kubernetes_cluster.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"kubeconfig"},
			},
		},
	})
}

// TestOfflineDtcloudKubernetesCluster_autoscaling sizes the default group with
// bounds, moves them, and hands the size back to worker_count.
func TestOfflineDtcloudKubernetesCluster_autoscaling(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	autoscaled := func(minCount, maxCount int) string {
		return fmt.Sprintf(`  autoscaling_enabled = true
  worker_autoscaling {
    min_count = %d
    max_count = %d
  }`, minCount, maxCount)
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: clusterConfig(server.URL, "v1.33.10", autoscaled(2, 4)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "autoscaling_enabled", "true"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_autoscaling.0.min_count", "2"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_autoscaling.0.max_count", "4"),
					// The group starts at its minimum.
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_count", "2"),
				),
			},
			{
				Config: clusterConfig(server.URL, "v1.33.10", autoscaled(1, 5)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_autoscaling.0.min_count", "1"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_autoscaling.0.max_count", "5"),
					noChangesWhileBusy(api),
				),
			},
			// Removing the bounds without a size keeps the size the autoscaler left.
			{
				Config: clusterConfig(server.URL, "v1.33.10", "  autoscaling_enabled = true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_autoscaling.#", "0"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_count", "2"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.lastGroupUpdate["autoScaling"] != false || api.lastGroupUpdate["nodeCount"] != float64(2) {
							return fmt.Errorf("want autoScaling false with nodeCount 2, sent %v", api.lastGroupUpdate)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudKubernetesCluster_fixedGroupOnAutoscalingCluster: the create
// request cannot say "autoscaler installed, default group fixed", so the
// provider fixes the group right after.
func TestOfflineDtcloudKubernetesCluster_fixedGroupOnAutoscalingCluster(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: clusterConfig(server.URL, "v1.33.10", "  autoscaling_enabled = true\n  worker_count = 2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_count", "2"),
					resource.TestCheckResourceAttr("dtcloud_kubernetes_cluster.test", "worker_autoscaling.#", "0"),
					noChangesWhileBusy(api),
				),
			},
		},
	})
}

// TestOfflineDtcloudKubernetesCluster_planTimeRules covers the combinations the
// API takes and builds something else from, or refuses only half-way.
func TestOfflineDtcloudKubernetesCluster_planTimeRules(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	cases := []struct {
		hcl  string
		want string
	}{
		{"  worker_autoscaling {\n    min_count = 1\n    max_count = 2\n  }", `needs autoscaling_enabled = true`},
		{"", `set worker_count, or worker_autoscaling`},
		{"  autoscaling_enabled = true\n  worker_autoscaling {\n    min_count = 3\n    max_count = 2\n  }", `min_count \(3\) is larger than max_count \(2\)`},
		{"  worker_count = 1\n  worker_floating_ip_disabled = true", `needs floating_ip_enabled = true`},
		{"  worker_count = 1\n  master_lb_floating_ip_enabled = true", `needs high_availability = true`},
		{"  worker_count = 1\n  worker_autoscaling {\n    min_count = 1\n    max_count = 2\n  }", `conflicts with`},
	}
	steps := make([]resource.TestStep, 0, len(cases)+1)
	for _, c := range cases {
		steps = append(steps, resource.TestStep{
			Config:      clusterConfig(server.URL, "v1.33.10", c.hcl),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(c.want),
		})
	}
	steps = append(steps, resource.TestStep{
		Config:      strings.Replace(clusterConfig(server.URL, "v1.33.10", "  worker_count = 1"), `"tf-acc-k8s"`, `"1-starts-with-a-digit"`, 1),
		PlanOnly:    true,
		ExpectError: regexp.MustCompile(`must start with a letter`),
	})

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps:             steps,
	})
	if api.creates != 0 {
		t.Fatalf("a cluster was created for a configuration refused at plan time")
	}
}

// TestOfflineDtcloudKubernetesCluster_failedCreate: a create the platform fails
// surfaces its fault, leaves the cluster tainted, and still destroys.
func TestOfflineDtcloudKubernetesCluster_failedCreate(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					api.failCreates = true
				},
				Config:      clusterConfig(server.URL, "v1.33.10", "  worker_count = 1"),
				ExpectError: regexp.MustCompile(`is CREATE_FAILED: default-worker: Resource CREATE failed: quota exceeded`),
			},
		},
	})
}

// TestOfflineDtcloudKubernetesCluster_deletedOutsideTerraform: a cluster gone from
// the platform drops out of state, and the next plan builds it again.
func TestOfflineDtcloudKubernetesCluster_deletedOutsideTerraform(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				Config: clusterConfig(server.URL, "v1.33.10", "  worker_count = 1"),
				Check: func(*terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, c := range api.clusters {
						c.deleted = true
					}
					return nil
				},
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudKubernetesCluster_failedCreateDeletesDespiteStaleStatus: a
// delete is accepted while the platform still shows CREATE_FAILED for a moment.
// That old status must not be read as the delete failing.
func TestOfflineDtcloudKubernetesCluster_failedCreateDeletesDespiteStaleStatus(t *testing.T) {
	api := newFakeKubernetesAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := clusterConfig(server.URL, "v1.33.10", "  worker_count = 1")
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      clustersGone(api),
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					api.failCreates = true
				},
				Config:      config,
				ExpectError: regexp.MustCompile(`is CREATE_FAILED`),
			},
			{
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					api.staleReads = 1
				},
				Config:  config,
				Destroy: true,
			},
		},
	})
}
