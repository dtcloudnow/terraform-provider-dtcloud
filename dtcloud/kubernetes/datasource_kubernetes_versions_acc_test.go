package kubernetes_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudKubernetesVersionsDataSource_basic reads the versions a cluster
// can be built with. The latest one has to be among them: the cluster tests
// build with it.
func TestAccDtcloudKubernetesVersionsDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_kubernetes_versions.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudKubernetesVersionsDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(dataSourceName, "versions"),
					resource.TestCheckResourceAttrSet(dataSourceName, "versions.0.version"),
					resource.TestMatchResourceAttr(dataSourceName, "latest_version", versionPattern),
					resource.TestCheckTypeSetElemAttrPair(dataSourceName, "versions.*.version", dataSourceName, "latest_version"),
				),
			},
		},
	})
}

const testAccDtcloudKubernetesVersionsDataSourceConfig = `
data "dtcloud_kubernetes_versions" "test" {}
`
