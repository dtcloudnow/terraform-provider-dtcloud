package image_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudImagesDataSource_basic reads the image catalogue and looks one
// entry up again by id through the singular data source, which has to agree
// with the list on every field the two share.
func TestAccDtcloudImagesDataSource_basic(t *testing.T) {
	listName := "data.dtcloud_images.test"
	imageName := "data.dtcloud_image.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudImagesDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(listName, "images"),
					resource.TestCheckResourceAttrSet(listName, "images.0.id"),
					resource.TestCheckResourceAttrSet(listName, "images.0.name"),
					resource.TestCheckResourceAttrSet(listName, "images.0.status"),
					resource.TestCheckResourceAttrPair(imageName, "id", listName, "images.0.id"),
					resource.TestCheckResourceAttrPair(imageName, "name", listName, "images.0.name"),
				),
			},
		},
	})
}

// TestAccDtcloudImageVersionsDataSource_basic reads the catalogue of OS
// versions a VM can be built from.
func TestAccDtcloudImageVersionsDataSource_basic(t *testing.T) {
	dataSourceName := "data.dtcloud_image_versions.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudImageVersionsDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckListNotEmpty(dataSourceName, "versions"),
					resource.TestCheckResourceAttrSet(dataSourceName, "versions.0.id"),
					resource.TestCheckResourceAttrSet(dataSourceName, "versions.0.type"),
					resource.TestCheckResourceAttrSet(dataSourceName, "versions.0.version"),
				),
			},
		},
	})
}

const testAccDtcloudImagesDataSourceConfig = `
data "dtcloud_images" "test" {}

data "dtcloud_image" "test" {
  id = data.dtcloud_images.test.images[0].id
}
`

const testAccDtcloudImageVersionsDataSourceConfig = `
data "dtcloud_image_versions" "test" {}
`
