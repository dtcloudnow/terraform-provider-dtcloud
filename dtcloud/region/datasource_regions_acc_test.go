package region_test

import (
	"os"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudRegionsDataSource_basic reads the region catalogue. The region
// the tests run in has to be among the ones listed.
func TestAccDtcloudRegionsDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_regions.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudRegionsDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(dataSourceName, "regions"),
					resource.TestCheckResourceAttrSet(dataSourceName, "regions.0.id"),
					resource.TestCheckResourceAttrSet(dataSourceName, "regions.0.name"),
					resource.TestCheckTypeSetElemAttr(dataSourceName, "ids.*", os.Getenv("DTCLOUD_REGION_ID")),
				),
			},
		},
	})
}

const testAccDtcloudRegionsDataSourceConfig = `
data "dtcloud_regions" "test" {}
`
