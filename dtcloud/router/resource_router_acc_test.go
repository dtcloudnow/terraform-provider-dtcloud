package router_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// A router is always created with a gateway: the platform builds every router
// with one, and the provider asks for external_network_id on create.

func testAccDtcloudRouter_basic(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_router", testAccRouterExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterConfig_basic(name, externalNetworkID),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttr(resourceName, "enable_snat", "true"),
					resource.TestCheckResourceAttr(resourceName, "external_network_id", externalNetworkID),
					resource.TestCheckResourceAttr(resourceName, "external_fixed_ip.#", "1"),
					resource.TestCheckResourceAttrSet(resourceName, "external_fixed_ip.0.ip_address"),
					resource.TestCheckResourceAttr(resourceName, "admin_state_up", "true"),
					resource.TestCheckResourceAttr(resourceName, "status", "ACTIVE"),
					resource.TestCheckResourceAttr(resourceName, "project_id", acctest.TestProjectID()),
					resource.TestCheckResourceAttrSet(resourceName, "created_at"),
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

// testAccDtcloudRouter_update renames the router, turns SNAT off, takes the
// gateway away and gives it back. The router's id is what interfaces and routes
// hang on, so every step has to be an update.
func testAccDtcloudRouter_update(t *testing.T) {
	name := acctest.RandomName("rtr")
	renamed := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router.test"

	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_router", testAccRouterExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterConfig_basic(name, externalNetworkID),
				Check:  acctest.CheckExists(resourceName, testAccRouterExists),
			},
			{
				Config:           testAccDtcloudRouterConfig_snat(renamed, externalNetworkID, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", renamed),
					resource.TestCheckResourceAttr(resourceName, "enable_snat", "false"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:           testAccDtcloudRouterConfig_noGateway(renamed),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "external_network_id", ""),
					resource.TestCheckResourceAttr(resourceName, "external_fixed_ip.#", "0"),
				),
			},
			{
				Config:           testAccDtcloudRouterConfig_basic(renamed, externalNetworkID),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "external_network_id", externalNetworkID),
					resource.TestCheckResourceAttr(resourceName, "external_fixed_ip.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "enable_snat", "true"),
				),
			},
		},
	})
}

func testAccDtcloudRouter_disappears(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_router", testAccRouterExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterConfig_basic(name, externalNetworkID),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccRouterExists),
					acctest.CheckResourceDisappears("dtcloud_router", resourceName),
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

// testAccRouterExists follows the resource's Read: a 404 and an answer without
// an id both mean the router is gone.
func testAccRouterExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.Router.GetRouterDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details != nil && details.ID != "", nil
}

// testAccRouterInterfaceExists follows the interface's Read: the port has to be
// among the router's interfaces. A router that is gone takes its interfaces
// with it.
func testAccRouterInterfaceExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	routerID, portID, ok := strings.Cut(rs.Primary.ID, ":")
	if !ok {
		return false, fmt.Errorf("unexpected router interface id %q", rs.Primary.ID)
	}
	interfaces, _, err := client.Router.ListRouterInterfaces(ctx, routerID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, iface := range interfaces {
		if iface.ID == portID {
			return true, nil
		}
	}
	return false, nil
}

// testAccRouterStaticRouteExists looks the route up in its router's route list,
// by the destination and next hop state records for it.
func testAccRouterStaticRouteExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	routes, _, err := client.Router.ListRouterStaticRoutes(ctx, rs.Primary.Attributes["router_id"], nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, route := range routes {
		if route.DestinationSubnet == rs.Primary.Attributes["destination"] &&
			route.NextHop == rs.Primary.Attributes["next_hop"] {
			return true, nil
		}
	}
	return false, nil
}

// The router tests create networks and interfaces too, so all of them have to
// be gone at the end.
var testAccCheckRouterTreeDestroy = resource.ComposeTestCheckFunc(
	acctest.CheckDestroy("dtcloud_router_static_route", testAccRouterStaticRouteExists),
	acctest.CheckDestroy("dtcloud_router_interface", testAccRouterInterfaceExists),
	acctest.CheckDestroy("dtcloud_router", testAccRouterExists),
)

func testAccDtcloudRouterConfig_basic(name, externalNetworkID string) string {
	return fmt.Sprintf(`
resource "dtcloud_router" "test" {
  name                = %[1]q
  external_network_id = %[2]q
}
`, name, externalNetworkID)
}

// Only valid for a router that already exists: the gateway can be taken away,
// but a router is not created without one.
func testAccDtcloudRouterConfig_noGateway(name string) string {
	return fmt.Sprintf(`
resource "dtcloud_router" "test" {
  name = %[1]q
}
`, name)
}

func testAccDtcloudRouterConfig_snat(name, externalNetworkID string, snat bool) string {
	return fmt.Sprintf(`
resource "dtcloud_router" "test" {
  name                = %[1]q
  external_network_id = %[2]q
  enable_snat         = %[3]t
}
`, name, externalNetworkID, snat)
}

// testAccDtcloudRouter_upgradeFromLastRelease applies a router with an
// interface and a route with the last release, and plans with this code, which
// has to find nothing to change.
func testAccDtcloudRouter_upgradeFromLastRelease(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	config := testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, "192.168.100.0/24", "10.32.0.10")

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { acctest.PreCheck(t) },
		CheckDestroy: testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: acctest.LastReleaseProviders(),
				Config:            config,
				Check:             acctest.CheckExists("dtcloud_router_static_route.test", testAccRouterStaticRouteExists),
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
