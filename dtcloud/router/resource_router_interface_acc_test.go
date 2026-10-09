package router_test

import (
	"fmt"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func testAccDtcloudRouterInterface_basic(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router_interface.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterInterfaceConfig(name, externalNetworkID, "a"),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterInterfaceExists),
					resource.TestCheckResourceAttrPair(resourceName, "router_id", "dtcloud_router.test", "id"),
					resource.TestCheckResourceAttrPair(resourceName, "network_id", "dtcloud_network.a", "id"),
					resource.TestCheckResourceAttrPair(resourceName, "network_name", "dtcloud_network.a", "name"),
					resource.TestCheckResourceAttrPair(resourceName, "subnet_id", "dtcloud_network.a", "subnet_id"),
					resource.TestCheckResourceAttrPair(resourceName, "cidr", "dtcloud_network.a", "cidr"),
					resource.TestCheckResourceAttrPair(resourceName, "ip_address", "dtcloud_network.a", "gateway_ip"),
					resource.TestCheckResourceAttr(resourceName, "port_security_enabled", "true"),
					resource.TestCheckResourceAttrSet(resourceName, "port_id"),
					resource.TestCheckResourceAttrSet(resourceName, "status"),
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

// An interface cannot be moved, so attaching another network replaces it.
func testAccDtcloudRouterInterface_forceNew(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router_interface.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterInterfaceConfig(name, externalNetworkID, "a"),
				Check:  acctest.CheckExists(resourceName, testAccRouterInterfaceExists),
			},
			{
				Config: testAccDtcloudRouterInterfaceConfig(name, externalNetworkID, "b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterInterfaceExists),
					resource.TestCheckResourceAttrPair(resourceName, "network_id", "dtcloud_network.b", "id"),
				),
			},
		},
	})
}

// Asking for an address goes through a different attach path from letting the
// platform choose, and only that path takes port_security_enabled.
func testAccDtcloudRouterInterface_ipAddress(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router_interface.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterConfig_basic(name, externalNetworkID) + fmt.Sprintf(`
resource "dtcloud_network" "a" {
  name = "%[1]s-a"
  cidr = "10.32.0.0/24"
}

resource "dtcloud_router_interface" "test" {
  router_id             = dtcloud_router.test.id
  network_id            = dtcloud_network.a.id
  ip_address            = "10.32.0.10"
  port_security_enabled = false
}
`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterInterfaceExists),
					resource.TestCheckResourceAttr(resourceName, "ip_address", "10.32.0.10"),
					resource.TestCheckResourceAttr(resourceName, "port_security_enabled", "false"),
					resource.TestCheckResourceAttrPair(resourceName, "subnet_id", "dtcloud_network.a", "subnet_id"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// Nothing reports port security, so an import assumes the default.
				ImportStateVerifyIgnore: []string{"port_security_enabled"},
			},
		},
	})
}

func testAccDtcloudRouterInterface_disappears(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router_interface.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterInterfaceConfig(name, externalNetworkID, "a"),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterInterfaceExists),
					acctest.CheckResourceDisappears("dtcloud_router_interface", resourceName),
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

// Two networks exist from the start, so switching the interface between them
// changes only the interface. which is "a" or "b".
func testAccDtcloudRouterInterfaceConfig(name, externalNetworkID, which string) string {
	return testAccDtcloudRouterConfig_basic(name, externalNetworkID) + fmt.Sprintf(`
resource "dtcloud_network" "a" {
  name = "%[1]s-a"
  cidr = "10.30.0.0/24"
}

resource "dtcloud_network" "b" {
  name = "%[1]s-b"
  cidr = "10.31.0.0/24"
}

resource "dtcloud_router_interface" "test" {
  router_id  = dtcloud_router.test.id
  network_id = dtcloud_network.%[2]s.id
}
`, name, which)
}
