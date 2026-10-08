package securitygroup_test

import (
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudMyIPDataSource_basic asks the platform which address the
// caller comes from. The value depends on where the test runs, so only its form
// is asserted.
func TestAccDtcloudMyIPDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_my_ip.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudMyIPDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(dataSourceName, "ip"),
					resource.TestMatchResourceAttr(dataSourceName, "cidr", regexp.MustCompile(`/(32|128)$`)),
				),
			},
		},
	})
}

const testAccDtcloudMyIPDataSourceConfig = `
data "dtcloud_my_ip" "test" {}
`
