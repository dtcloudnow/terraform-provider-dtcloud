package limit_test

import (
	"fmt"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudProjectLimitsDataSource_basic reads the test project's limits.
// Which limits exist is the platform's choice, so the test asserts there are
// some and that names and the quota map agree in size.
func TestAccDtcloudProjectLimitsDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_project_limits.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudProjectLimitsDataSourceConfig(acctest.TestProjectID()),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(dataSourceName, "names"),
					resource.TestCheckResourceAttrPair(dataSourceName, "names.#", dataSourceName, "quotas.%"),
				),
			},
		},
	})
}

func testAccDtcloudProjectLimitsDataSourceConfig(projectID string) string {
	return fmt.Sprintf(`
data "dtcloud_project_limits" "test" {
  project_id = %[1]q
}
`, projectID)
}
