package securitygroup_test

import (
	"fmt"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudSecurityGroupDataSource_basic reads a group back by id and by
// name, which have to land on the same group, and through the list filtered by
// name.
func TestAccDtcloudSecurityGroupDataSource_basic(t *testing.T) {
	name := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group.test"
	byID := "data.dtcloud_security_group.by_id"
	byName := "data.dtcloud_security_group.by_name"
	listName := "data.dtcloud_security_groups.by_name"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_security_group", testAccSecurityGroupExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupDataSourceConfig(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(byID, "description", resourceName, "description"),
					resource.TestCheckResourceAttrPair(byID, "inbound_rule.#", resourceName, "inbound_rule.#"),
					resource.TestCheckResourceAttrPair(byID, "outbound_rule.#", resourceName, "outbound_rule.#"),
					resource.TestCheckResourceAttrPair(byName, "id", resourceName, "id"),
					resource.TestCheckResourceAttr(listName, "security_groups.#", "1"),
					resource.TestCheckResourceAttrPair(listName, "security_groups.0.id", resourceName, "id"),
				),
			},
		},
	})
}

func testAccDtcloudSecurityGroupDataSourceConfig(name string) string {
	return testAccDtcloudSecurityGroupConfig_description(name, "read back by data sources") + fmt.Sprintf(`
data "dtcloud_security_group" "by_id" {
  id = dtcloud_security_group.test.id
}

data "dtcloud_security_group" "by_name" {
  name = %[1]q

  depends_on = [dtcloud_security_group.test]
}

data "dtcloud_security_groups" "by_name" {
  name = %[1]q

  depends_on = [dtcloud_security_group.test]
}
`, name)
}
