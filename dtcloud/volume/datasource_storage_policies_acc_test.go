package volume_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudStoragePoliciesDataSource_basic reads the storage policies the
// region offers. Volumes are created against one of these names.
func TestAccDtcloudStoragePoliciesDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_storage_policies.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudStoragePoliciesDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(dataSourceName, "policies"),
					resource.TestCheckResourceAttrSet(dataSourceName, "policies.0.id"),
					resource.TestCheckResourceAttrSet(dataSourceName, "policies.0.name"),
					resource.TestCheckResourceAttrPair(dataSourceName, "names.#", dataSourceName, "policies.#"),
				),
			},
		},
	})
}

const testAccDtcloudStoragePoliciesDataSourceConfig = `
data "dtcloud_storage_policies" "test" {}
`
