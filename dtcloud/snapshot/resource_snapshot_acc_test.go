package snapshot_test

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

func TestAccDtcloudSnapshot_basic(t *testing.T) {
	name := acctest.RandomName("snap")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_snapshot.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_snapshot", testAccSnapshotExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSnapshotConfig_basic(name, policy),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSnapshotExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttrPair(resourceName, "volume_id", "dtcloud_volume.test", "id"),
					resource.TestCheckResourceAttr(resourceName, "description", ""),
					resource.TestCheckResourceAttr(resourceName, "status", "available"),
					resource.TestCheckResourceAttr(resourceName, "size", "1"),
					resource.TestCheckResourceAttr(resourceName, "storage_policy", policy),
					resource.TestCheckResourceAttr(resourceName, "project_id", acctest.TestProjectID()),
					resource.TestCheckResourceAttrSet(resourceName, "created_at"),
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

// TestAccDtcloudSnapshot_update renames the snapshot and sets and clears its
// description in place. Clearing goes out as a JSON null, the one form the API
// accepts for "no description".
func TestAccDtcloudSnapshot_update(t *testing.T) {
	name := acctest.RandomName("snap")
	renamed := acctest.RandomName("snap")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_snapshot.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_snapshot", testAccSnapshotExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSnapshotConfig_basic(name, policy),
				Check:  acctest.CheckExists(resourceName, testAccSnapshotExists),
			},
			{
				Config: testAccDtcloudSnapshotConfig_description(renamed, policy, "managed by an acceptance test"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", renamed),
					resource.TestCheckResourceAttr(resourceName, "description", "managed by an acceptance test"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccDtcloudSnapshotConfig_basic(renamed, policy),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "description", ""),
			},
		},
	})
}

// A snapshot belongs to one volume, so pointing it at another takes a new one.
func TestAccDtcloudSnapshot_forceNew(t *testing.T) {
	name := acctest.RandomName("snap")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_snapshot.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_snapshot", testAccSnapshotExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSnapshotConfig_twoVolumes(name, policy, "test"),
				Check:  acctest.CheckExists(resourceName, testAccSnapshotExists),
			},
			{
				Config: testAccDtcloudSnapshotConfig_twoVolumes(name, policy, "other"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSnapshotExists),
					resource.TestCheckResourceAttrPair(resourceName, "volume_id", "dtcloud_volume.other", "id"),
				),
			},
		},
	})
}

func TestAccDtcloudSnapshot_disappears(t *testing.T) {
	name := acctest.RandomName("snap")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_snapshot.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_snapshot", testAccSnapshotExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSnapshotConfig_basic(name, policy),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSnapshotExists),
					acctest.CheckResourceDisappears("dtcloud_snapshot", resourceName),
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

// TestAccDtcloudSnapshotDataSource_basic reads a snapshot back by id, through
// the filtered list, and through the volume's own snapshot list.
func TestAccDtcloudSnapshotDataSource_basic(t *testing.T) {
	name := acctest.RandomName("snap")
	policy := acctest.StoragePolicy(t)
	resourceName := "dtcloud_snapshot.test"
	byID := "data.dtcloud_snapshot.test"
	listName := "data.dtcloud_snapshots.by_volume"
	volumeList := "data.dtcloud_volume_snapshots.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_snapshot", testAccSnapshotExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSnapshotDataSourceConfig(name, policy),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(byID, "volume_id", resourceName, "volume_id"),
					resource.TestCheckResourceAttrPair(byID, "size", resourceName, "size"),
					resource.TestCheckResourceAttrPair(byID, "status", resourceName, "status"),
					resource.TestCheckResourceAttrPair(byID, "storage_policy", resourceName, "storage_policy"),
					resource.TestCheckResourceAttrPair(byID, "description", resourceName, "description"),
					resource.TestCheckResourceAttr(listName, "snapshots.#", "1"),
					resource.TestCheckResourceAttrPair(listName, "snapshots.0.id", resourceName, "id"),
					resource.TestCheckResourceAttr(volumeList, "snapshots.#", "1"),
					resource.TestCheckResourceAttrPair(volumeList, "snapshots.0.id", resourceName, "id"),
				),
			},
		},
	})
}

// testAccSnapshotExists follows the resource's Read: a 404 and an answer
// without an id both mean the snapshot is gone.
func testAccSnapshotExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.Snapshot.GetSnapshotDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.Snapshot.ID != "", nil
}

func testAccDtcloudSnapshotConfig_volume(name, policy string) string {
	return fmt.Sprintf(`
resource "dtcloud_volume" "test" {
  name           = "%[1]s-vol"
  size           = 1
  storage_policy = %[2]q
}
`, name, policy)
}

func testAccDtcloudSnapshotConfig_basic(name, policy string) string {
	return testAccDtcloudSnapshotConfig_volume(name, policy) + fmt.Sprintf(`
resource "dtcloud_snapshot" "test" {
  name      = %[1]q
  volume_id = dtcloud_volume.test.id
}
`, name)
}

func testAccDtcloudSnapshotConfig_description(name, policy, description string) string {
	return testAccDtcloudSnapshotConfig_volume(name, policy) + fmt.Sprintf(`
resource "dtcloud_snapshot" "test" {
  name        = %[1]q
  volume_id   = dtcloud_volume.test.id
  description = %[2]q
}
`, name, description)
}

func testAccDtcloudSnapshotConfig_twoVolumes(name, policy, volume string) string {
	return testAccDtcloudSnapshotConfig_volume(name, policy) + fmt.Sprintf(`
resource "dtcloud_volume" "other" {
  name           = "%[1]s-other"
  size           = 1
  storage_policy = %[2]q
}

resource "dtcloud_snapshot" "test" {
  name      = %[1]q
  volume_id = dtcloud_volume.%[3]s.id
}
`, name, policy, volume)
}

func testAccDtcloudSnapshotDataSourceConfig(name, policy string) string {
	return testAccDtcloudSnapshotConfig_basic(name, policy) + `
data "dtcloud_snapshot" "test" {
  id = dtcloud_snapshot.test.id
}

data "dtcloud_snapshots" "by_volume" {
  volume_id = dtcloud_snapshot.test.volume_id

  depends_on = [dtcloud_snapshot.test]
}

data "dtcloud_volume_snapshots" "test" {
  volume_id = dtcloud_snapshot.test.volume_id

  depends_on = [dtcloud_snapshot.test]
}
`
}
