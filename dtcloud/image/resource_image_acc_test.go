package image_test

import (
	"context"
	"fmt"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Capturing a volume copies all of it into the image store, so every test here
// is a long one.

// imageImportIgnore lists what the API does not report back about how an image
// was made.
var imageImportIgnore = []string{"source_volume_id", "source_snapshot_id", "disk_format", "container_format"}

func TestAccDtcloudImage_basic(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping a long-running test in short mode")
	}

	name := acctest.RandomName("img")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_image.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_image", testAccImageExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudImageConfig_fromVolume(name, policy, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccImageExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttrPair(resourceName, "source_volume_id", "dtcloud_volume.source", "id"),
					resource.TestCheckResourceAttr(resourceName, "disk_format", "qcow2"),
					resource.TestCheckResourceAttr(resourceName, "container_format", "bare"),
					resource.TestCheckResourceAttr(resourceName, "visibility", "shared"),
					resource.TestCheckResourceAttr(resourceName, "status", "active"),
					resource.TestCheckResourceAttrSet(resourceName, "type"),
					resource.TestCheckResourceAttrSet(resourceName, "size"),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: imageImportIgnore,
			},
		},
	})
}

// TestAccDtcloudImage_update changes the four things an image changes in place.
// The data behind it stays; a replacement would capture the volume again.
func TestAccDtcloudImage_update(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping a long-running test in short mode")
	}

	name := acctest.RandomName("img")
	renamed := acctest.RandomName("img")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_image.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_image", testAccImageExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudImageConfig_fromVolume(name, policy, ""),
				Check:  acctest.CheckExists(resourceName, testAccImageExists),
			},
			{
				Config: testAccDtcloudImageConfig_fromVolume(renamed, policy, `
  visibility = "private"
  min_disk   = 2
  os_distro  = "cirros"
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", renamed),
					resource.TestCheckResourceAttr(resourceName, "visibility", "private"),
					resource.TestCheckResourceAttr(resourceName, "min_disk", "2"),
					resource.TestCheckResourceAttr(resourceName, "os_distro", "cirros"),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: imageImportIgnore,
			},
		},
	})
}

// TestAccDtcloudImage_fromSnapshot builds an image from a snapshot instead of a
// volume. The platform picks the formats then, so none are given.
func TestAccDtcloudImage_fromSnapshot(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping a long-running test in short mode")
	}

	name := acctest.RandomName("img")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_image.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_image", testAccImageExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudImageConfig_fromSnapshot(name, policy),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccImageExists),
					resource.TestCheckResourceAttrPair(resourceName, "source_snapshot_id", "dtcloud_snapshot.source", "id"),
					resource.TestCheckResourceAttr(resourceName, "status", "active"),
				),
			},
		},
	})
}

func TestAccDtcloudImage_disappears(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping a long-running test in short mode")
	}

	name := acctest.RandomName("img")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_image.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_image", testAccImageExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudImageConfig_fromVolume(name, policy, ""),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccImageExists),
					acctest.CheckResourceDisappears("dtcloud_image", resourceName),
				),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// testAccImageExists follows the resource's Read: a 404 and an answer without
// an id both mean the image is gone.
func testAccImageExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.Image.GetImageDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.ID != "", nil
}

// extra is spliced into the image block, for the arguments an update test sets.
func testAccDtcloudImageConfig_fromVolume(name, policy, extra string) string {
	return fmt.Sprintf(`
resource "dtcloud_volume" "source" {
  name           = "%[1]s-source"
  size           = 1
  storage_policy = %[2]q
}

resource "dtcloud_image" "test" {
  name             = %[1]q
  source_volume_id = dtcloud_volume.source.id
  disk_format      = "qcow2"
%[3]s}
`, name, policy, extra)
}

func testAccDtcloudImageConfig_fromSnapshot(name, policy string) string {
	return fmt.Sprintf(`
resource "dtcloud_volume" "source" {
  name           = "%[1]s-source"
  size           = 1
  storage_policy = %[2]q
}

resource "dtcloud_snapshot" "source" {
  name      = "%[1]s-snap"
  volume_id = dtcloud_volume.source.id
}

resource "dtcloud_image" "test" {
  name               = %[1]q
  source_snapshot_id = dtcloud_snapshot.source.id
}
`, name, policy)
}
