package volume_test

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

func TestAccDtcloudVolume_basic(t *testing.T) {
	name := acctest.RandomName("vol")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_volume.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeConfig_basic(name, 1, policy),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVolumeExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttr(resourceName, "size", "1"),
					resource.TestCheckResourceAttr(resourceName, "storage_policy", policy),
					resource.TestCheckResourceAttr(resourceName, "status", "available"),
					resource.TestCheckResourceAttr(resourceName, "bootable", "false"),
					resource.TestCheckResourceAttr(resourceName, "attached_to", ""),
					resource.TestCheckResourceAttr(resourceName, "attached_to_id", ""),
					resource.TestCheckResourceAttrSet(resourceName, "volume_type"),
					resource.TestCheckResourceAttrSet(resourceName, "created"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccDtcloudVolume_update renames the volume, gives it a description and
// grows it, all in place. Growing is the change that matters: a replacement
// would throw the data away.
func TestAccDtcloudVolume_update(t *testing.T) {
	name := acctest.RandomName("vol")
	renamed := acctest.RandomName("vol")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_volume.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeConfig_basic(name, 1, policy),
				Check:  acctest.CheckExists(resourceName, testAccVolumeExists),
			},
			{
				Config: testAccDtcloudVolumeConfig_description(renamed, 2, policy, "managed by an acceptance test"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVolumeExists),
					resource.TestCheckResourceAttr(resourceName, "name", renamed),
					resource.TestCheckResourceAttr(resourceName, "size", "2"),
					resource.TestCheckResourceAttr(resourceName, "description", "managed by an acceptance test"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// The API takes a description but never reports one back.
				ImportStateVerifyIgnore: []string{"description"},
			},
		},
	})
}

// TestAccDtcloudVolume_storagePolicy moves a volume to another storage policy,
// which the platform does in place.
func TestAccDtcloudVolume_storagePolicy(t *testing.T) {
	name := acctest.RandomName("vol")
	policies := acctest.StoragePolicies(t, 2)
	resourceName := "dtcloud_volume.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeConfig_basic(name, 1, policies[0]),
				Check:  acctest.CheckExists(resourceName, testAccVolumeExists),
			},
			{
				Config: testAccDtcloudVolumeConfig_basic(name, 1, policies[1]),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "storage_policy", policies[1]),
			},
		},
	})
}

// TestAccDtcloudVolume_clone copies one volume into another. The source is a
// create-time argument, so changing it replaces the copy.
func TestAccDtcloudVolume_clone(t *testing.T) {
	name := acctest.RandomName("vol")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_volume.clone"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeConfig_clone(name, policy, "source"),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVolumeExists),
					resource.TestCheckResourceAttrPair(resourceName, "source_volume_id", "dtcloud_volume.source", "id"),
					resource.TestCheckResourceAttr(resourceName, "size", "1"),
				),
			},
			{
				Config: testAccDtcloudVolumeConfig_clone(name, policy, "other"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.TestCheckResourceAttrPair(resourceName, "source_volume_id", "dtcloud_volume.other", "id"),
			},
		},
	})
}

// TestAccDtcloudVolume_fromSnapshot restores a volume from a snapshot of
// another, larger than the snapshot, which the platform allows.
func TestAccDtcloudVolume_fromSnapshot(t *testing.T) {
	name := acctest.RandomName("vol")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_volume.restored"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeConfig_fromSnapshot(name, policy),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVolumeExists),
					resource.TestCheckResourceAttrPair(resourceName, "source_snapshot_id", "dtcloud_snapshot.source", "id"),
					resource.TestCheckResourceAttr(resourceName, "size", "2"),
					resource.TestCheckResourceAttr(resourceName, "status", "available"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// The source is a create-time argument the API does not report.
				ImportStateVerifyIgnore: []string{"source_snapshot_id"},
			},
		},
	})
}

// TestAccDtcloudVolume_fromImage writes an image onto a new volume, which makes
// it bootable and carries the image's details.
func TestAccDtcloudVolume_fromImage(t *testing.T) {
	name := acctest.RandomName("vol")
	policy := acctest.StoragePolicy(t)
	image := acctest.BootImage(t)
	resourceName := "dtcloud_volume.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeConfig_fromImage(name, image, policy),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVolumeExists),
					resource.TestCheckResourceAttr(resourceName, "image_id", image.ID),
					resource.TestCheckResourceAttr(resourceName, "size", fmt.Sprint(image.MinDiskGB)),
					resource.TestCheckResourceAttr(resourceName, "status", "available"),
					resource.TestCheckResourceAttr(resourceName, "bootable", "true"),
					resource.TestCheckResourceAttr(resourceName, "image_metadata.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "image_metadata.0.image_id", image.ID),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// The source is a create-time argument the API does not report.
				ImportStateVerifyIgnore: []string{"image_id"},
			},
		},
	})
}

func TestAccDtcloudVolume_disappears(t *testing.T) {
	name := acctest.RandomName("vol")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_volume.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_volume", testAccVolumeExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVolumeConfig_basic(name, 1, policy),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVolumeExists),
					acctest.CheckResourceDisappears("dtcloud_volume", resourceName),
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

// testAccVolumeExists follows the resource's Read: a 404 and an answer without
// an id both mean the volume is gone.
func testAccVolumeExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.Volume.GetVolumeDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.ID != "", nil
}

func testAccDtcloudVolumeConfig_basic(name string, size int, policy string) string {
	return fmt.Sprintf(`
resource "dtcloud_volume" "test" {
  name           = %[1]q
  size           = %[2]d
  storage_policy = %[3]q
}
`, name, size, policy)
}

func testAccDtcloudVolumeConfig_description(name string, size int, policy, description string) string {
	return fmt.Sprintf(`
resource "dtcloud_volume" "test" {
  name           = %[1]q
  size           = %[2]d
  storage_policy = %[3]q
  description    = %[4]q
}
`, name, size, policy, description)
}

func testAccDtcloudVolumeConfig_fromSnapshot(name, policy string) string {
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

resource "dtcloud_volume" "restored" {
  name               = %[1]q
  size               = 2
  storage_policy     = %[2]q
  source_snapshot_id = dtcloud_snapshot.source.id
}
`, name, policy)
}

// The volume is the image's smallest boot disk, the size a VM boots it on.
func testAccDtcloudVolumeConfig_fromImage(name string, image acctest.Image, policy string) string {
	return fmt.Sprintf(`
resource "dtcloud_volume" "test" {
  name           = %[1]q
  size           = %[2]d
  storage_policy = %[3]q
  image_id       = %[4]q
}
`, name, image.MinDiskGB, policy, image.ID)
}

// Two candidate sources exist from the start, so switching the clone between
// them changes only its source.
func testAccDtcloudVolumeConfig_clone(name, policy, source string) string {
	return fmt.Sprintf(`
resource "dtcloud_volume" "source" {
  name           = "%[1]s-source"
  size           = 1
  storage_policy = %[2]q
}

resource "dtcloud_volume" "other" {
  name           = "%[1]s-other"
  size           = 1
  storage_policy = %[2]q
}

resource "dtcloud_volume" "clone" {
  name             = %[1]q
  size             = 1
  storage_policy   = %[2]q
  source_volume_id = dtcloud_volume.%[3]s.id
}
`, name, policy, source)
}
