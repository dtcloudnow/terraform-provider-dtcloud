package sshkey_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccDtcloudSSHKey_basic(t *testing.T) {
	name := acctest.RandomName("ssh")
	publicKey := acctest.RandSSHPublicKey(t)
	resourceName := "dtcloud_ssh_key.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_ssh_key", testAccSSHKeyExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSSHKeyConfig(name, publicKey),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSSHKeyExists),
					resource.TestCheckResourceAttr(resourceName, "id", name),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttr(resourceName, "public_key", publicKey),
					resource.TestMatchResourceAttr(resourceName, "fingerprint", regexp.MustCompile(`^([0-9a-f]{2}:){15}[0-9a-f]{2}$`)),
					resource.TestCheckResourceAttrSet(resourceName, "created_at"),
					resource.TestCheckResourceAttrSet(resourceName, "user_id"),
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

func TestAccDtcloudSSHKey_disappears(t *testing.T) {
	name := acctest.RandomName("ssh")
	publicKey := acctest.RandSSHPublicKey(t)
	resourceName := "dtcloud_ssh_key.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_ssh_key", testAccSSHKeyExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSSHKeyConfig(name, publicKey),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSSHKeyExists),
					acctest.CheckResourceDisappears("dtcloud_ssh_key", resourceName),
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

// A key cannot be edited, so a new public key under the same name replaces it.
func TestAccDtcloudSSHKey_forceNew(t *testing.T) {
	name := acctest.RandomName("ssh")
	publicKey := acctest.RandSSHPublicKey(t)
	otherKey := acctest.RandSSHPublicKey(t)
	resourceName := "dtcloud_ssh_key.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_ssh_key", testAccSSHKeyExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSSHKeyConfig(name, publicKey),
				Check:  acctest.CheckExists(resourceName, testAccSSHKeyExists),
			},
			{
				Config: testAccDtcloudSSHKeyConfig(name, otherKey),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSSHKeyExists),
					resource.TestCheckResourceAttr(resourceName, "public_key", otherKey),
				),
			},
		},
	})
}

// The name is the key's identity, so a second key with the same name has to be
// refused rather than silently adopting the first one.
func TestAccDtcloudSSHKey_requiresImport(t *testing.T) {
	name := acctest.RandomName("ssh")
	publicKey := acctest.RandSSHPublicKey(t)

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_ssh_key", testAccSSHKeyExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSSHKeyConfig(name, publicKey),
				Check:  acctest.CheckExists("dtcloud_ssh_key.test", testAccSSHKeyExists),
			},
			{
				Config:      testAccDtcloudSSHKeyConfig_duplicate(name, publicKey),
				ExpectError: regexp.MustCompile(`Error creating SSH key`),
			},
		},
	})
}

// testAccSSHKeyExists follows the resource's Read: a 404 and a soft-deleted key
// both mean the key is gone.
func testAccSSHKeyExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.SSHKeys.GetDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details != nil && !details.Keypair.Deleted, nil
}

func testAccDtcloudSSHKeyConfig(name, publicKey string) string {
	return fmt.Sprintf(`
resource "dtcloud_ssh_key" "test" {
  name       = %[1]q
  public_key = %[2]q
}
`, name, publicKey)
}

func testAccDtcloudSSHKeyConfig_duplicate(name, publicKey string) string {
	return testAccDtcloudSSHKeyConfig(name, publicKey) + `
resource "dtcloud_ssh_key" "duplicate" {
  name       = dtcloud_ssh_key.test.name
  public_key = dtcloud_ssh_key.test.public_key
}
`
}
