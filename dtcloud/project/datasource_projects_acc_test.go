package project_test

import (
	"fmt"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudProjectsDataSource_basic reads the projects on the account. The
// active project is the one PreCheck already insisted on, so the data source
// has to report the same.
func TestAccDtcloudProjectsDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_projects.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudProjectsDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(dataSourceName, "projects"),
					resource.TestCheckResourceAttr(dataSourceName, "active_project_id", acctest.TestProjectID()),
					resource.TestCheckResourceAttrSet(dataSourceName, "active_project_name"),
					resource.TestCheckTypeSetElemNestedAttrs(dataSourceName, "projects.*", map[string]string{
						"id": acctest.TestProjectID(),
					}),
				),
			},
		},
	})
}

// TestAccDtcloudProjectQuotasDataSource_basic reads the test project's usage.
// Usage moves while other tests run, so only the shape is asserted.
func TestAccDtcloudProjectQuotasDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_project_quotas.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudProjectQuotasDataSourceConfig(acctest.TestProjectID()),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dataSourceName, "cpu.#", "1"),
					resource.TestCheckResourceAttrSet(dataSourceName, "cpu.0.quota"),
					resource.TestCheckResourceAttr(dataSourceName, "ram.#", "1"),
					resource.TestCheckResourceAttr(dataSourceName, "floating_ips.#", "1"),
					resource.TestCheckResourceAttr(dataSourceName, "vm_status.#", "1"),
					resource.TestCheckResourceAttrSet(dataSourceName, "vm_status.0.count"),
				),
			},
		},
	})
}

const testAccDtcloudProjectsDataSourceConfig = `
data "dtcloud_projects" "test" {}
`

func testAccDtcloudProjectQuotasDataSourceConfig(projectID string) string {
	return fmt.Sprintf(`
data "dtcloud_project_quotas" "test" {
  project_id = %[1]q
}
`, projectID)
}
