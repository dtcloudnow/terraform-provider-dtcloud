package flavor_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudFlavorsDataSource_basic reads the compute flavor catalogue, and
// then filters it by the name of its own first entry: the filtered list must
// still hold that flavor.
func TestAccDtcloudFlavorsDataSource_basic(t *testing.T) {
	allName := "data.dtcloud_flavors.all"
	byName := "data.dtcloud_flavors.by_name"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudFlavorsDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(allName, "flavors"),
					resource.TestCheckResourceAttrSet(allName, "flavors.0.id"),
					resource.TestCheckResourceAttrSet(allName, "flavors.0.name"),
					resource.TestCheckResourceAttrSet(allName, "flavors.0.vcpus"),
					resource.TestCheckResourceAttrSet(allName, "flavors.0.ram"),
					acctest.CheckListNotEmpty(byName, "flavors"),
					resource.TestCheckResourceAttrPair(byName, "flavors.0.name", allName, "flavors.0.name"),
				),
			},
		},
	})
}

// TestAccDtcloudLBFlavorsDataSource_basic reads the load balancer flavor
// catalogue, which is separate from the compute one.
func TestAccDtcloudLBFlavorsDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_lb_flavors.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBFlavorsDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(dataSourceName, "flavors"),
					resource.TestCheckResourceAttrSet(dataSourceName, "flavors.0.id"),
					resource.TestCheckResourceAttrSet(dataSourceName, "flavors.0.name"),
					resource.TestCheckResourceAttrSet(dataSourceName, "flavors.0.ha"),
				),
			},
		},
	})
}

const testAccDtcloudFlavorsDataSourceConfig = `
data "dtcloud_flavors" "all" {}

data "dtcloud_flavors" "by_name" {
  name = data.dtcloud_flavors.all.flavors[0].name
}
`

const testAccDtcloudLBFlavorsDataSourceConfig = `
data "dtcloud_lb_flavors" "test" {}
`
