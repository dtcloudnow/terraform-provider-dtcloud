package network_test

import (
	"context"
	"fmt"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccDtcloudNetwork_basic(t *testing.T) {
	name := acctest.RandomName("net")
	resourceName := "dtcloud_network.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudNetworkConfig_basic(name, "10.20.0.0/24"),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccNetworkExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttr(resourceName, "cidr", "10.20.0.0/24"),
					resource.TestCheckResourceAttr(resourceName, "ipam_enabled", "true"),
					resource.TestCheckResourceAttr(resourceName, "enable_dhcp", "true"),
					resource.TestCheckResourceAttr(resourceName, "no_gateway", "false"),
					resource.TestCheckResourceAttr(resourceName, "gateway_ip", "10.20.0.1"),
					resource.TestCheckResourceAttr(resourceName, "dns_nameservers.#", "0"),
					acctest.CheckListNotEmpty(resourceName, "allocation_pools"),
					resource.TestCheckResourceAttr(resourceName, "network_type", "Virtual"),
					resource.TestCheckResourceAttr(resourceName, "ip_version", "4"),
					resource.TestCheckResourceAttrSet(resourceName, "subnet_id"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccDtcloudNetwork_update changes every subnet setting the resource
// updates in place, and then puts them back. Each change has to be an update,
// never a replacement: the network's id is what VMs and routers hold on to.
func TestAccDtcloudNetwork_update(t *testing.T) {
	name := acctest.RandomName("net")
	renamed := acctest.RandomName("net")
	resourceName := "dtcloud_network.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudNetworkConfig_basic(name, "10.21.0.0/24"),
				Check:  acctest.CheckExists(resourceName, testAccNetworkExists),
			},
			{
				Config: testAccDtcloudNetworkConfig_subnetSettings(renamed, "10.21.0.0/24"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccNetworkExists),
					resource.TestCheckResourceAttr(resourceName, "name", renamed),
					resource.TestCheckResourceAttr(resourceName, "gateway_ip", "10.21.0.254"),
					resource.TestCheckResourceAttr(resourceName, "enable_dhcp", "false"),
					resource.TestCheckResourceAttr(resourceName, "dns_nameservers.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "dns_nameservers.0", "1.1.1.1"),
					resource.TestCheckResourceAttr(resourceName, "dns_nameservers.1", "8.8.8.8"),
					resource.TestCheckResourceAttr(resourceName, "allocation_pools.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "allocation_pools.0.start", "10.21.0.10"),
					resource.TestCheckResourceAttr(resourceName, "allocation_pools.0.end", "10.21.0.100"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccDtcloudNetworkConfig_basic(name, "10.21.0.0/24"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttr(resourceName, "enable_dhcp", "true"),
					resource.TestCheckResourceAttr(resourceName, "dns_nameservers.#", "0"),
				),
			},
		},
	})
}

// TestAccDtcloudNetwork_isolated removes the gateway from an existing network
// and restores it. no_gateway is applied by a subnet update after create, so
// the round trip on a live network is the path that matters.
func TestAccDtcloudNetwork_isolated(t *testing.T) {
	name := acctest.RandomName("net")
	resourceName := "dtcloud_network.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudNetworkConfig_noGateway(name, "10.22.0.0/24", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccNetworkExists),
					resource.TestCheckResourceAttr(resourceName, "no_gateway", "true"),
					resource.TestCheckResourceAttr(resourceName, "gateway_ip", ""),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccDtcloudNetworkConfig_noGateway(name, "10.22.0.0/24", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "no_gateway", "false"),
					resource.TestCheckResourceAttr(resourceName, "gateway_ip", "10.22.0.1"),
				),
			},
			{
				Config: testAccDtcloudNetworkConfig_noGateway(name, "10.22.0.0/24", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "gateway_ip", ""),
			},
		},
	})
}

// The subnet's range cannot be changed in place, so a new cidr replaces the
// network.
func TestAccDtcloudNetwork_forceNew(t *testing.T) {
	name := acctest.RandomName("net")
	resourceName := "dtcloud_network.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudNetworkConfig_basic(name, "10.23.0.0/24"),
				Check:  acctest.CheckExists(resourceName, testAccNetworkExists),
			},
			{
				Config: testAccDtcloudNetworkConfig_basic(name, "10.23.1.0/24"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccNetworkExists),
					resource.TestCheckResourceAttr(resourceName, "cidr", "10.23.1.0/24"),
				),
			},
		},
	})
}

// TestAccDtcloudNetwork_withoutIPAM covers a network with no subnet at all.
func TestAccDtcloudNetwork_withoutIPAM(t *testing.T) {
	name := acctest.RandomName("net")
	resourceName := "dtcloud_network.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudNetworkConfig_withoutIPAM(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccNetworkExists),
					resource.TestCheckResourceAttr(resourceName, "ipam_enabled", "false"),
					resource.TestCheckResourceAttr(resourceName, "subnet_id", ""),
					resource.TestCheckResourceAttr(resourceName, "allocation_pools.#", "0"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccDtcloudNetwork_disappears(t *testing.T) {
	name := acctest.RandomName("net")
	resourceName := "dtcloud_network.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudNetworkConfig_basic(name, "10.24.0.0/24"),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccNetworkExists),
					acctest.CheckResourceDisappears("dtcloud_network", resourceName),
				),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// testAccNetworkExists follows the resource's Read: a 404 and an answer with no
// network in it both mean the network is gone.
func testAccNetworkExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.Network.GetNetworkDetails(ctx, rs.Primary.ID)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.NetworkConfiguration.ID != "", nil
}

func testAccDtcloudNetworkConfig_basic(name, cidr string) string {
	return fmt.Sprintf(`
resource "dtcloud_network" "test" {
  name = %[1]q
  cidr = %[2]q
}
`, name, cidr)
}

// The gateway and the pool sit at opposite ends of the range so that neither
// overlaps the other.
func testAccDtcloudNetworkConfig_subnetSettings(name, cidr string) string {
	return fmt.Sprintf(`
resource "dtcloud_network" "test" {
  name            = %[1]q
  cidr            = %[2]q
  gateway_ip      = cidrhost(%[2]q, 254)
  enable_dhcp     = false
  dns_nameservers = ["1.1.1.1", "8.8.8.8"]

  allocation_pools {
    start = cidrhost(%[2]q, 10)
    end   = cidrhost(%[2]q, 100)
  }
}
`, name, cidr)
}

func testAccDtcloudNetworkConfig_noGateway(name, cidr string, noGateway bool) string {
	return fmt.Sprintf(`
resource "dtcloud_network" "test" {
  name       = %[1]q
  cidr       = %[2]q
  no_gateway = %[3]t
}
`, name, cidr, noGateway)
}

func testAccDtcloudNetworkConfig_withoutIPAM(name string) string {
	return fmt.Sprintf(`
resource "dtcloud_network" "test" {
  name         = %[1]q
  ipam_enabled = false
}
`, name)
}

// TestAccDtcloudNetwork_upgradeFromLastRelease applies with the last release
// and plans with this code, which has to find nothing to change: upgrading the
// provider must not touch anyone's networks. Only arguments the release knew
// are used.
func TestAccDtcloudNetwork_upgradeFromLastRelease(t *testing.T) {
	name := acctest.RandomName("net")
	config := testAccDtcloudNetworkConfig_basic(name, "10.26.0.0/24")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { acctest.PreCheck(t) },
		CheckDestroy: acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				ExternalProviders: acctest.LastReleaseProviders(),
				Config:            config,
				Check:             acctest.CheckExists("dtcloud_network.test", testAccNetworkExists),
			},
			{
				ProviderFactories: acctest.ProviderFactories(),
				Config:            config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
