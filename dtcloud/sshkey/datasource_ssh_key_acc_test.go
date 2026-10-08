package sshkey_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudSSHKeyDataSource_basic reads a key back through both data
// sources: the singular one has to agree with the resource on every field, and
// the list has to contain it.
func TestAccDtcloudSSHKeyDataSource_basic(t *testing.T) {
	name := acctest.RandomName("ssh")
	publicKey := acctest.RandSSHPublicKey(t)
	resourceName := "dtcloud_ssh_key.test"
	dataSourceName := "data.dtcloud_ssh_key.test"
	listName := "data.dtcloud_ssh_keys.all"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_ssh_key", testAccSSHKeyExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSSHKeyDataSourceConfig(name, publicKey),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(dataSourceName, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(dataSourceName, "public_key", resourceName, "public_key"),
					resource.TestCheckResourceAttrPair(dataSourceName, "fingerprint", resourceName, "fingerprint"),
					resource.TestCheckResourceAttrPair(dataSourceName, "created_at", resourceName, "created_at"),
					resource.TestCheckResourceAttrPair(dataSourceName, "user_id", resourceName, "user_id"),
					resource.TestCheckTypeSetElemAttr(listName, "names.*", name),
				),
			},
		},
	})
}

func testAccDtcloudSSHKeyDataSourceConfig(name, publicKey string) string {
	return testAccDtcloudSSHKeyConfig(name, publicKey) + `
data "dtcloud_ssh_key" "test" {
  name = dtcloud_ssh_key.test.name
}

data "dtcloud_ssh_keys" "all" {
  depends_on = [dtcloud_ssh_key.test]
}
`
}
