package securitygroup_test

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

func TestAccDtcloudSecurityGroup_basic(t *testing.T) {
	name := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_security_group", testAccSecurityGroupExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupConfig_basic(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSecurityGroupExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttr(resourceName, "description", ""),
					resource.TestCheckResourceAttrSet(resourceName, "inbound_rule.#"),
					resource.TestCheckResourceAttrSet(resourceName, "outbound_rule.#"),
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

// TestAccDtcloudSecurityGroup_update renames the group, gives it a description
// and takes the description away again, all in place.
func TestAccDtcloudSecurityGroup_update(t *testing.T) {
	name := acctest.RandomName("sg")
	renamed := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_security_group", testAccSecurityGroupExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupConfig_basic(name),
				Check:  acctest.CheckExists(resourceName, testAccSecurityGroupExists),
			},
			{
				Config: testAccDtcloudSecurityGroupConfig_description(renamed, "managed by an acceptance test"),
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
				Config: testAccDtcloudSecurityGroupConfig_basic(renamed),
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

func TestAccDtcloudSecurityGroup_disappears(t *testing.T) {
	name := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_security_group", testAccSecurityGroupExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupConfig_basic(name),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSecurityGroupExists),
					acctest.CheckResourceDisappears("dtcloud_security_group", resourceName),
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

// testAccSecurityGroupExists follows the resource's Read: a 404 and an answer
// without an id both mean the group is gone.
func testAccSecurityGroupExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.SecurityGroup.GetSecurityGroupDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.ID != "", nil
}

func testAccDtcloudSecurityGroupConfig_basic(name string) string {
	return fmt.Sprintf(`
resource "dtcloud_security_group" "test" {
  name = %[1]q
}
`, name)
}

func testAccDtcloudSecurityGroupConfig_description(name, description string) string {
	return fmt.Sprintf(`
resource "dtcloud_security_group" "test" {
  name        = %[1]q
  description = %[2]q
}
`, name, description)
}

// TestAccDtcloudSecurityGroup_upgradeFromLastRelease applies with the last
// release and plans with this code, which has to find nothing to change.
func TestAccDtcloudSecurityGroup_upgradeFromLastRelease(t *testing.T) {
	name := acctest.RandomName("sg")
	config := testAccDtcloudSecurityGroupConfig_description(name, "managed by an acceptance test")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { acctest.PreCheck(t) },
		CheckDestroy: acctest.CheckDestroy("dtcloud_security_group", testAccSecurityGroupExists),
		Steps: []resource.TestStep{
			{
				ExternalProviders: acctest.LastReleaseProviders(),
				Config:            config,
				Check:             acctest.CheckExists("dtcloud_security_group.test", testAccSecurityGroupExists),
			},
			{
				ProviderFactories: acctest.ProviderFactories(),
				Config:            config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
