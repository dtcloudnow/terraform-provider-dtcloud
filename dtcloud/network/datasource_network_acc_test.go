package network_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudNetworkDataSource_basic reads a network back through both data
// sources: by id it has to match the resource field for field, and the list
// filtered by name has to hold exactly that network.
func TestAccDtcloudNetworkDataSource_basic(t *testing.T) {
	name := acctest.RandomName("net")
	resourceName := "dtcloud_network.test"
	dataSourceName := "data.dtcloud_network.test"
	listName := "data.dtcloud_networks.by_name"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_network", testAccNetworkExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudNetworkDataSourceConfig(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(dataSourceName, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(dataSourceName, "cidr", resourceName, "cidr"),
					resource.TestCheckResourceAttrPair(dataSourceName, "gateway_ip", resourceName, "gateway_ip"),
					resource.TestCheckResourceAttrPair(dataSourceName, "subnet_id", resourceName, "subnet_id"),
					resource.TestCheckResourceAttrPair(dataSourceName, "enable_dhcp", resourceName, "enable_dhcp"),
					resource.TestCheckResourceAttrPair(dataSourceName, "ipam_enabled", resourceName, "ipam_enabled"),
					resource.TestCheckResourceAttrPair(dataSourceName, "network_type", resourceName, "network_type"),
					resource.TestCheckResourceAttrPair(dataSourceName, "allocation_pools.#", resourceName, "allocation_pools.#"),
					resource.TestCheckResourceAttr(listName, "networks.#", "1"),
					resource.TestCheckResourceAttrPair(listName, "networks.0.id", resourceName, "id"),
					resource.TestCheckResourceAttrPair(listName, "networks.0.subnet_id", resourceName, "subnet_id"),
					resource.TestCheckResourceAttrPair(listName, "networks.0.cidr", resourceName, "cidr"),
				),
			},
		},
	})
}

func testAccDtcloudNetworkDataSourceConfig(name string) string {
	return testAccDtcloudNetworkConfig_basic(name, "10.25.0.0/24") + `
data "dtcloud_network" "test" {
  id = dtcloud_network.test.id
}

data "dtcloud_networks" "by_name" {
  name = dtcloud_network.test.name
}
`
}
