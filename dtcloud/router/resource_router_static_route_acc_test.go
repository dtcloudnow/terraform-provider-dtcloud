package router_test

import (
	"fmt"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func testAccDtcloudRouterStaticRoute_basic(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router_static_route.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, "192.168.100.0/24", "10.32.0.10"),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterStaticRouteExists),
					resource.TestCheckResourceAttrPair(resourceName, "router_id", "dtcloud_router.test", "id"),
					resource.TestCheckResourceAttr(resourceName, "destination", "192.168.100.0/24"),
					resource.TestCheckResourceAttr(resourceName, "next_hop", "10.32.0.10"),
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

// testAccDtcloudRouterStaticRoute_update moves the route to another destination
// and then another next hop. Both are swapped in one write, so there is never a
// moment without the route.
func testAccDtcloudRouterStaticRoute_update(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router_static_route.test"

	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, "192.168.100.0/24", "10.32.0.10"),
				Check:  acctest.CheckExists(resourceName, testAccRouterStaticRouteExists),
			},
			{
				Config:           testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, "192.168.200.0/24", "10.32.0.10"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterStaticRouteExists),
					resource.TestCheckResourceAttr(resourceName, "destination", "192.168.200.0/24"),
				),
			},
			{
				Config:           testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, "192.168.200.0/24", "10.32.0.20"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterStaticRouteExists),
					resource.TestCheckResourceAttr(resourceName, "next_hop", "10.32.0.20"),
				),
			},
		},
	})
}

func testAccDtcloudRouterStaticRoute_disappears(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router_static_route.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, "192.168.100.0/24", "10.32.0.10"),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterStaticRouteExists),
					acctest.CheckResourceDisappears("dtcloud_router_static_route", resourceName),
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

// A next hop has to sit on a network the router is attached to, so the route
// depends on the interface.
func testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, destination, nextHop string) string {
	return testAccDtcloudRouterConfig_basic(name, externalNetworkID) + fmt.Sprintf(`
resource "dtcloud_network" "test" {
  name = %[1]q
  cidr = "10.32.0.0/24"
}

resource "dtcloud_router_interface" "test" {
  router_id  = dtcloud_router.test.id
  network_id = dtcloud_network.test.id
}

resource "dtcloud_router_static_route" "test" {
  router_id   = dtcloud_router.test.id
  destination = %[2]q
  next_hop    = %[3]q

  depends_on = [dtcloud_router_interface.test]
}
`, name, destination, nextHop)
}
