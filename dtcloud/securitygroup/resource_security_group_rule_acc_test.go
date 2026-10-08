package securitygroup_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccDtcloudSecurityGroupRule_basic(t *testing.T) {
	name := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group_rule.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckSecurityGroupRuleDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupRuleConfig_tcp(name, 22, "10.1.2.3/8"),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSecurityGroupRuleExists),
					resource.TestCheckResourceAttrPair(resourceName, "security_group_id", "dtcloud_security_group.test", "id"),
					resource.TestCheckResourceAttr(resourceName, "direction", "ingress"),
					resource.TestCheckResourceAttr(resourceName, "ethertype", "IPv4"),
					resource.TestCheckResourceAttr(resourceName, "protocol", "tcp"),
					resource.TestCheckResourceAttr(resourceName, "port_range_min", "22"),
					resource.TestCheckResourceAttr(resourceName, "port_range_max", "22"),
					resource.TestCheckResourceAttr(resourceName, "remote_ip_prefix", "10.1.2.3/8"),
					resource.TestCheckResourceAttr(resourceName, "normalized_cidr", "10.0.0.0/8"),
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

// A rule cannot be edited, so a different port replaces it.
func TestAccDtcloudSecurityGroupRule_forceNew(t *testing.T) {
	name := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group_rule.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckSecurityGroupRuleDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupRuleConfig_tcp(name, 22, "10.0.0.0/8"),
				Check:  acctest.CheckExists(resourceName, testAccSecurityGroupRuleExists),
			},
			{
				Config: testAccDtcloudSecurityGroupRuleConfig_tcp(name, 443, "10.0.0.0/8"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSecurityGroupRuleExists),
					resource.TestCheckResourceAttr(resourceName, "port_range_min", "443"),
				),
			},
		},
	})
}

// TestAccDtcloudSecurityGroupRule_remoteGroupAndICMP lets the members of one group in
// through another, and an ICMP echo rule alongside it, where the two port
// fields mean type and code.
func TestAccDtcloudSecurityGroupRule_remoteGroupAndICMP(t *testing.T) {
	name := acctest.RandomName("sg")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckSecurityGroupRuleDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupRuleConfig_remoteGroupAndICMP(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists("dtcloud_security_group_rule.from_peer", testAccSecurityGroupRuleExists),
					resource.TestCheckResourceAttrPair("dtcloud_security_group_rule.from_peer", "remote_group_id", "dtcloud_security_group.peer", "id"),
					resource.TestCheckResourceAttr("dtcloud_security_group_rule.from_peer", "remote_ip_prefix", ""),
					acctest.CheckExists("dtcloud_security_group_rule.ping", testAccSecurityGroupRuleExists),
					resource.TestCheckResourceAttr("dtcloud_security_group_rule.ping", "protocol", "icmp"),
					resource.TestCheckResourceAttr("dtcloud_security_group_rule.ping", "port_range_min", "8"),
					resource.TestCheckResourceAttr("dtcloud_security_group_rule.ping", "port_range_max", "0"),
				),
			},
			{
				ResourceName:      "dtcloud_security_group_rule.from_peer",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "dtcloud_security_group_rule.ping",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccDtcloudSecurityGroupRule_disappears(t *testing.T) {
	name := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group_rule.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckSecurityGroupRuleDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupRuleConfig_tcp(name, 22, "10.0.0.0/8"),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSecurityGroupRuleExists),
					acctest.CheckResourceDisappears("dtcloud_security_group_rule", resourceName),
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

// Deleting the group takes its rules with it. Refresh has to drop the rule
// rather than fail on it, so that the plan can recreate both.
func TestAccDtcloudSecurityGroupRule_disappears_SecurityGroup(t *testing.T) {
	name := acctest.RandomName("sg")
	resourceName := "dtcloud_security_group_rule.test"
	groupName := "dtcloud_security_group.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckSecurityGroupRuleDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudSecurityGroupRuleConfig_tcp(name, 22, "10.0.0.0/8"),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccSecurityGroupRuleExists),
					acctest.CheckResourceDisappears("dtcloud_security_group", groupName),
				),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(groupName, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// testAccSecurityGroupRuleExists follows the resource's Read, which finds a
// rule by listing its group's rules. A deleted group answers with an empty
// list, not a 404, so both come out as "gone".
func testAccSecurityGroupRuleExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	groupID, ruleID, ok := strings.Cut(rs.Primary.ID, ":")
	if !ok {
		return false, fmt.Errorf("unexpected rule id %q", rs.Primary.ID)
	}
	rules, _, err := client.SecurityGroup.GetSecurityGroupRules(ctx, groupID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, r := range rules.SecurityGroupRules {
		if r.ID == ruleID {
			return true, nil
		}
	}
	return false, nil
}

func testAccDtcloudSecurityGroupRuleConfig_tcp(name string, port int, prefix string) string {
	return testAccDtcloudSecurityGroupConfig_basic(name) + fmt.Sprintf(`
resource "dtcloud_security_group_rule" "test" {
  security_group_id = dtcloud_security_group.test.id
  direction         = "ingress"
  protocol          = "tcp"
  port_range_min    = %[1]d
  port_range_max    = %[1]d
  remote_ip_prefix  = %[2]q
}
`, port, prefix)
}

func testAccDtcloudSecurityGroupRuleConfig_remoteGroupAndICMP(name string) string {
	return testAccDtcloudSecurityGroupConfig_basic(name) + fmt.Sprintf(`
resource "dtcloud_security_group" "peer" {
  name = "%[1]s-peer"
}

resource "dtcloud_security_group_rule" "from_peer" {
  security_group_id = dtcloud_security_group.test.id
  direction         = "ingress"
  protocol          = "tcp"
  port_range_min    = 5432
  port_range_max    = 5432
  remote_group_id   = dtcloud_security_group.peer.id
}

resource "dtcloud_security_group_rule" "ping" {
  security_group_id = dtcloud_security_group.test.id
  direction         = "ingress"
  protocol          = "icmp"
  port_range_min    = 8
  port_range_max    = 0
  remote_ip_prefix  = "0.0.0.0/0"
}
`, name)
}

// The rule tests create their groups too, so both have to be gone at the end.
var testAccCheckSecurityGroupRuleDestroy = resource.ComposeTestCheckFunc(
	acctest.CheckDestroy("dtcloud_security_group_rule", testAccSecurityGroupRuleExists),
	acctest.CheckDestroy("dtcloud_security_group", testAccSecurityGroupExists),
)
