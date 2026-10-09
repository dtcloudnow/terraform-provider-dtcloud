package loadbalancer_test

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

// TestAccDtcloudLB_serial runs every load balancer test one at a time. A load
// balancer takes minutes to build and the project's quota allows only a few,
// so these are also the longest tests in the suite.
func TestAccDtcloudLB_serial(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping long-running tests in short mode")
	}
	t.Parallel()

	acctest.RunSerialTests(t, map[string]func(t *testing.T){
		"LB_basic":                        testAccDtcloudLB_basic,
		"LB_update":                       testAccDtcloudLB_update,
		"LB_disappears":                   testAccDtcloudLB_disappears,
		"LB_tree":                         testAccDtcloudLB_tree,
		"LBBalancingPool_basic":           testAccDtcloudLBBalancingPool_basic,
		"LBBalancingPool_update":          testAccDtcloudLBBalancingPool_update,
		"LBListener_disappears_LB":        testAccDtcloudLBListener_disappears_LB,
		"LB_newFloatingIP":                testAccDtcloudLB_newFloatingIP,
		"LBListener_insertHeaders":        testAccDtcloudLBListener_insertHeaders,
		"LBBalancingPool_terminatedHTTPS": testAccDtcloudLBBalancingPool_terminatedHTTPS,
		"LB_upgradeFromLastRelease":       testAccDtcloudLB_upgradeFromLastRelease,
	})
}

// lbImportIgnore lists what the API does not report back about how a load
// balancer was asked for: the VIP anchor, the network type and `enabled`.
var lbImportIgnore = []string{"enabled", "network_type", "vip_network_id", "vip_subnet_id", "vip_port_id"}

func testAccDtcloudLB_basic(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	resourceName := "dtcloud_lb.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_lb", testAccLBExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBConfig(name, flavorID, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccLBExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttr(resourceName, "flavor_id", flavorID),
					resource.TestCheckResourceAttr(resourceName, "status", "Active"),
					resource.TestCheckResourceAttr(resourceName, "enabled", "true"),
					resource.TestCheckResourceAttr(resourceName, "description", ""),
					resource.TestCheckResourceAttrPair(resourceName, "network.0.id", "dtcloud_network.test", "id"),
					resource.TestCheckResourceAttrSet(resourceName, "network.0.ip"),
					resource.TestCheckResourceAttrSet(resourceName, "vip_port_id"),
					resource.TestCheckResourceAttrSet(resourceName, "flavor_name"),
					resource.TestCheckResourceAttr(resourceName, "floating_ip", ""),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: lbImportIgnore,
			},
		},
	})
}

// testAccDtcloudLB_update changes the three things a load balancer changes in
// place. Anything else rebuilds it, which takes its address with it.
func testAccDtcloudLB_update(t *testing.T) {
	name := acctest.RandomName("lb")
	renamed := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	resourceName := "dtcloud_lb.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_lb", testAccLBExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBConfig(name, flavorID, ""),
				Check:  acctest.CheckExists(resourceName, testAccLBExists),
			},
			{
				Config: testAccDtcloudLBConfig(renamed, flavorID, `
  description = "managed by an acceptance test"
  enabled     = false
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", renamed),
					resource.TestCheckResourceAttr(resourceName, "description", "managed by an acceptance test"),
					resource.TestCheckResourceAttr(resourceName, "enabled", "false"),
				),
			},
		},
	})
}

func testAccDtcloudLB_disappears(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	resourceName := "dtcloud_lb.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_lb", testAccLBExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBConfig(name, flavorID, ""),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccLBExists),
					acctest.CheckResourceDisappears("dtcloud_lb", resourceName),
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

// testAccDtcloudLB_newFloatingIP has a public address allocated with the load
// balancer, which the destroy has to release: deleting a load balancer only
// detaches its address. The VIP network reaches the public one through a
// router, without which the address cannot be attached.
func testAccDtcloudLB_newFloatingIP(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_lb.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: resource.ComposeTestCheckFunc(
			acctest.CheckDestroy("dtcloud_lb", testAccLBExists),
			testAccCheckLBFloatingIPReleased,
		),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBConfig_newFloatingIP(name, flavorID, externalNetworkID),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccLBExists),
					resource.TestMatchResourceAttr(resourceName, "floating_ip", ipv4Pattern),
					resource.TestCheckResourceAttr(resourceName, "floating_ip_allocated", "true"),
					resource.TestCheckResourceAttr(resourceName, "status", "Active"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// Only the create that asked for "NEW" knows the address is its own,
				// and the network it came from is not reported.
				ImportStateVerifyIgnore: append([]string{"floating_ip_allocated", "external_network_id"}, lbImportIgnore...),
			},
		},
	})
}

var ipv4Pattern = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)

// testAccCheckLBFloatingIPReleased fails if an address a load balancer
// allocated is still in the project. Deleting it is the provider's job, and a
// failure there is only a warning, so the destroy alone does not show it.
func testAccCheckLBFloatingIPReleased(s *terraform.State) error {
	meta, err := acctest.Meta()
	if err != nil {
		return err
	}
	rows, _, err := meta.DTClient().FloatingIps.List(context.Background(), nil)
	if err != nil {
		return err
	}
	for name, rs := range s.RootModule().Resources {
		if rs.Type != "dtcloud_lb" || rs.Primary.Attributes["floating_ip_allocated"] != "true" {
			continue
		}
		address := rs.Primary.Attributes["floating_ip"]
		for _, row := range rows {
			if row.IPAddress == address {
				return fmt.Errorf("%s allocated %s, which was not released (elastic IP %s)", name, address, row.ID)
			}
		}
	}
	return nil
}

// testAccLBExists follows the resource's Read: a 404 and an answer without an
// id both mean the load balancer is gone.
func testAccLBExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.LoadBalancer.GetLoadBalancerDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.ID != "", nil
}

// The children of a load balancer are found in their parent's lists, by the id
// state records for them. A load balancer that is gone answers 404 for all of
// them.

func testAccLBListenerExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	listeners, _, err := client.LoadBalancer.ListLoadBalancerListeners(ctx, rs.Primary.Attributes["lb_id"], nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, l := range listeners {
		if l.ID == rs.Primary.Attributes["listener_id"] {
			return true, nil
		}
	}
	return false, nil
}

func testAccLBPoolExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	pools, _, err := client.LoadBalancer.ListLoadBalancerPools(ctx, rs.Primary.Attributes["lb_id"], nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, p := range pools {
		if p.ID == rs.Primary.Attributes["pool_id"] {
			return true, nil
		}
	}
	return false, nil
}

func testAccLBMemberExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	members, _, err := client.LoadBalancer.ListLoadBalancerMembers(ctx, rs.Primary.Attributes["lb_id"], rs.Primary.Attributes["pool_id"], nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, m := range members {
		if m.ID == rs.Primary.Attributes["member_id"] {
			return true, nil
		}
	}
	return false, nil
}

func testAccLBHealthMonitorExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	monitors, _, err := client.LoadBalancer.ListLoadBalancerHealthMonitors(ctx, rs.Primary.Attributes["lb_id"], nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, hm := range monitors.HealthMonitors {
		if hm.ID == rs.Primary.Attributes["health_monitor_id"] {
			return true, nil
		}
	}
	return false, nil
}

func testAccLBBalancingPoolExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	pools, _, err := client.LoadBalancer.ListLoadBalancerBalancingPools(ctx, rs.Primary.Attributes["lb_id"], nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, p := range pools {
		if p.ID == rs.Primary.Attributes["balancing_pool_id"] {
			return true, nil
		}
	}
	return false, nil
}

// extra is spliced into the load balancer block.
func testAccDtcloudLBConfig(name, flavorID, extra string) string {
	return fmt.Sprintf(`
resource "dtcloud_network" "test" {
  name = %[1]q
  cidr = "10.50.0.0/24"
}

resource "dtcloud_lb" "test" {
  name           = %[1]q
  flavor_id      = %[2]q
  vip_network_id = dtcloud_network.test.id
%[3]s}
`, name, flavorID, extra)
}

func testAccDtcloudLBConfig_newFloatingIP(name, flavorID, externalNetworkID string) string {
	return testAccDtcloudLBConfig(name, flavorID, fmt.Sprintf(`
  floating_ip         = "NEW"
  external_network_id = %[1]q

  depends_on = [dtcloud_router_interface.test]
`, externalNetworkID)) + fmt.Sprintf(`
resource "dtcloud_router" "test" {
  name                = %[1]q
  external_network_id = %[2]q
}

resource "dtcloud_router_interface" "test" {
  router_id  = dtcloud_router.test.id
  network_id = dtcloud_network.test.id
}
`, name, externalNetworkID)
}

// testAccDtcloudLB_upgradeFromLastRelease applies a load balancer with the last
// release and plans with this code, which has to find nothing to change.
func testAccDtcloudLB_upgradeFromLastRelease(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	config := testAccDtcloudLBConfig(name, flavorID, "")

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { acctest.PreCheck(t) },
		CheckDestroy: acctest.CheckDestroy("dtcloud_lb", testAccLBExists),
		Steps: []resource.TestStep{
			{
				ExternalProviders: acctest.LastReleaseProviders(),
				Config:            config,
				Check:             acctest.CheckExists("dtcloud_lb.test", testAccLBExists),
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
