package sweep

import (
	"context"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_image", &resource.Sweeper{
		Name:         "dtcloud_image",
		Dependencies: []string{"dtcloud_vm"},
		F:            sweepImages,
	})
}

// The image list includes the public catalogue; the name prefix is what keeps
// this to the images tests captured.
func sweepImages(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	images, _, err := c.Image.ListImages(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, img := range images {
		if isTestResource(img.Name) {
			ids = append(ids, img.ID)
			names = append(names, img.Name)
		}
	}
	return deleteAll("images", ids, names, func(id string) error {
		_, err := c.Image.DeleteImage(ctx, id, nil)
		return err
	})
}
