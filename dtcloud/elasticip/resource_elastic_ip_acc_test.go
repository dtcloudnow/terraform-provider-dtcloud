package elasticip_test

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

// Associating an address with a VM is covered with the VM tests, which have a
// port to give it.

func TestAccDtcloudElasticIP_basic(t *testing.T) {
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_elastic_ip.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_elastic_ip", testAccElasticIPExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudElasticIPConfig(externalNetworkID),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccElasticIPExists),
					resource.TestCheckResourceAttr(resourceName, "floating_network_id", externalNetworkID),
					resource.TestMatchResourceAttr(resourceName, "ip_address", regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)),
					resource.TestCheckResourceAttr(resourceName, "port_id", ""),
					resource.TestCheckResourceAttr(resourceName, "fixed_ip_address", ""),
					resource.TestCheckResourceAttrSet(resourceName, "status"),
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

func TestAccDtcloudElasticIP_disappears(t *testing.T) {
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_elastic_ip.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_elastic_ip", testAccElasticIPExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudElasticIPConfig(externalNetworkID),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccElasticIPExists),
					acctest.CheckResourceDisappears("dtcloud_elastic_ip", resourceName),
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

// TestAccDtcloudElasticIPDataSource_basic reads an address back by id and by
// the address itself, and finds it in the list filtered by network.
func TestAccDtcloudElasticIPDataSource_basic(t *testing.T) {
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_elastic_ip.test"
	byID := "data.dtcloud_elastic_ip.by_id"
	byAddress := "data.dtcloud_elastic_ip.by_address"
	listName := "data.dtcloud_elastic_ips.on_network"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_elastic_ip", testAccElasticIPExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudElasticIPDataSourceConfig(externalNetworkID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "ip_address", resourceName, "ip_address"),
					resource.TestCheckResourceAttrPair(byID, "floating_network_id", resourceName, "floating_network_id"),
					resource.TestCheckResourceAttrPair(byID, "status", resourceName, "status"),
					resource.TestCheckResourceAttrPair(byAddress, "id", resourceName, "id"),
					resource.TestCheckTypeSetElemAttrPair(listName, "ids.*", resourceName, "id"),
				),
			},
		},
	})
}

// testAccElasticIPExists follows the resource's Read: a 404 and an answer
// without an id both mean the address was released.
func testAccElasticIPExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.FloatingIps.GetDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details != nil && details.ID != "", nil
}

func testAccDtcloudElasticIPConfig(externalNetworkID string) string {
	return fmt.Sprintf(`
resource "dtcloud_elastic_ip" "test" {
  floating_network_id = %[1]q
}
`, externalNetworkID)
}

func testAccDtcloudElasticIPDataSourceConfig(externalNetworkID string) string {
	return testAccDtcloudElasticIPConfig(externalNetworkID) + `
data "dtcloud_elastic_ip" "by_id" {
  id = dtcloud_elastic_ip.test.id
}

data "dtcloud_elastic_ip" "by_address" {
  ip_address = dtcloud_elastic_ip.test.ip_address
}

data "dtcloud_elastic_ips" "on_network" {
  floating_network_id = dtcloud_elastic_ip.test.floating_network_id

  depends_on = [dtcloud_elastic_ip.test]
}
`
}
