package router_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// testAccDtcloudRouterDataSource_basic reads a router with one interface and
// one route back through all four router data sources.
func testAccDtcloudRouterDataSource_basic(t *testing.T) {
	name := acctest.RandomName("rtr")
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_router.test"
	byID := "data.dtcloud_router.test"
	listName := "data.dtcloud_routers.by_name"
	interfaces := "data.dtcloud_router_interfaces.test"
	routes := "data.dtcloud_router_static_routes.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckRouterTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRouterDataSourceConfig(name, externalNetworkID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(byID, "status", resourceName, "status"),
					resource.TestCheckResourceAttrPair(byID, "enable_snat", resourceName, "enable_snat"),
					resource.TestCheckResourceAttrPair(byID, "external_network_id", resourceName, "external_network_id"),
					resource.TestCheckResourceAttrPair(byID, "project_id", resourceName, "project_id"),
					resource.TestCheckResourceAttr(listName, "routers.#", "1"),
					resource.TestCheckResourceAttrPair(listName, "routers.0.id", resourceName, "id"),
					resource.TestCheckTypeSetElemAttrPair(interfaces, "interfaces.*.id", "dtcloud_router_interface.test", "port_id"),
					resource.TestCheckTypeSetElemAttrPair(interfaces, "interfaces.*.network_id", "dtcloud_network.test", "id"),
					resource.TestCheckResourceAttr(routes, "routes.#", "1"),
					resource.TestCheckResourceAttr(routes, "routes.0.destination", "192.168.100.0/24"),
					resource.TestCheckResourceAttr(routes, "routes.0.next_hop", "10.32.0.10"),
				),
			},
		},
	})
}

func testAccDtcloudRouterDataSourceConfig(name, externalNetworkID string) string {
	return testAccDtcloudRouterStaticRouteConfig(name, externalNetworkID, "192.168.100.0/24", "10.32.0.10") + `
data "dtcloud_router" "test" {
  id = dtcloud_router.test.id

  depends_on = [dtcloud_router_static_route.test]
}

data "dtcloud_routers" "by_name" {
  name = dtcloud_router.test.name

  depends_on = [dtcloud_router_static_route.test]
}

data "dtcloud_router_interfaces" "test" {
  router_id = dtcloud_router.test.id

  depends_on = [dtcloud_router_interface.test]
}

data "dtcloud_router_static_routes" "test" {
  router_id = dtcloud_router.test.id

  depends_on = [dtcloud_router_static_route.test]
}
`
}
