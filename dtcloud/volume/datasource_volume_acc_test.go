package volume_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudVolumeDataSource_basic reads a volume back by id, which has to
// match the resource field for field, and through the list filtered by name.
func TestAccDtcloudVolumeDataSource_basic(t *testing.T) {
	name := acctest.RandomName("vol")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_volume.test"
	byID := "data.dtcloud_volume.test"
	listName := "data.dtcloud_volumes.by_name"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeDataSourceConfig(name, policy),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(byID, "size", resourceName, "size"),
					resource.TestCheckResourceAttrPair(byID, "storage_policy", resourceName, "storage_policy"),
					resource.TestCheckResourceAttrPair(byID, "status", resourceName, "status"),
					resource.TestCheckResourceAttrPair(byID, "bootable", resourceName, "bootable"),
					resource.TestCheckResourceAttrPair(byID, "volume_type", resourceName, "volume_type"),
					resource.TestCheckResourceAttrPair(byID, "attached_to_id", resourceName, "attached_to_id"),
					resource.TestCheckResourceAttr(listName, "volumes.#", "1"),
					resource.TestCheckResourceAttrPair(listName, "volumes.0.id", resourceName, "id"),
					resource.TestCheckResourceAttrPair(listName, "volumes.0.size", resourceName, "size"),
				),
			},
		},
	})
}

func testAccDtcloudVolumeDataSourceConfig(name, policy string) string {
	return testAccDtcloudVolumeConfig_basic(name, 1, policy) + `
data "dtcloud_volume" "test" {
  id = dtcloud_volume.test.id
}

data "dtcloud_volumes" "by_name" {
  name = dtcloud_volume.test.name
}
`
}
