package loadbalancer_test

import (
	"fmt"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// The tests in this file build what hangs off a load balancer. They are run by
// TestAccDtcloudLB_serial.

// testAccDtcloudLBMember is the machine a member points at.
type testAccDtcloudLBMember struct {
	publicKey string
	flavorID  string
	image     acctest.Image
	policy    string
}

func newTestAccDtcloudLBMember(t *testing.T) testAccDtcloudLBMember {
	return testAccDtcloudLBMember{
		publicKey: acctest.RandSSHPublicKey(t),
		flavorID:  acctest.FlavorID(t),
		image:     acctest.BootImage(t),
		policy:    acctest.StoragePolicy(t),
	}
}

// testAccCheckLBTreeDestroy checks the whole tree is gone, children first.
var testAccCheckLBTreeDestroy = resource.ComposeTestCheckFunc(
	acctest.CheckDestroy("dtcloud_lb_member", testAccLBMemberExists),
	acctest.CheckDestroy("dtcloud_lb_health_monitor", testAccLBHealthMonitorExists),
	acctest.CheckDestroy("dtcloud_lb_pool", testAccLBPoolExists),
	acctest.CheckDestroy("dtcloud_lb_listener", testAccLBListenerExists),
	acctest.CheckDestroy("dtcloud_lb_balancing_pool", testAccLBBalancingPoolExists),
	acctest.CheckDestroy("dtcloud_lb", testAccLBExists),
)

// testAccDtcloudLB_tree builds a listener, a pool, a health monitor and a
// member pointing at a machine, changes what each changes in place, and imports
// each one by its composite id.
func testAccDtcloudLB_tree(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	member := newTestAccDtcloudLBMember(t)

	update := func(names ...string) []plancheck.PlanCheck {
		var checks []plancheck.PlanCheck
		for _, n := range names {
			checks = append(checks, plancheck.ExpectResourceAction(n, plancheck.ResourceActionUpdate))
		}
		return checks
	}

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckLBTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBTreeConfig(name, flavorID, member, "ROUND_ROBIN", 10, "first"),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists("dtcloud_lb_listener.test", testAccLBListenerExists),
					resource.TestCheckResourceAttr("dtcloud_lb_listener.test", "protocol", "HTTP"),
					resource.TestCheckResourceAttr("dtcloud_lb_listener.test", "protocol_port", "80"),
					resource.TestCheckResourceAttr("dtcloud_lb_listener.test", "description", "first"),

					acctest.CheckExists("dtcloud_lb_pool.test", testAccLBPoolExists),
					resource.TestCheckResourceAttr("dtcloud_lb_pool.test", "lb_algorithm", "ROUND_ROBIN"),
					resource.TestCheckResourceAttr("dtcloud_lb_pool.test", "backend_protocol_port", "8080"),

					acctest.CheckExists("dtcloud_lb_health_monitor.test", testAccLBHealthMonitorExists),
					resource.TestCheckResourceAttr("dtcloud_lb_health_monitor.test", "interval", "10"),
					resource.TestCheckResourceAttr("dtcloud_lb_health_monitor.test", "url_path", "/healthz"),

					acctest.CheckExists("dtcloud_lb_member.test", testAccLBMemberExists),
					resource.TestCheckResourceAttrPair("dtcloud_lb_member.test", "address", "dtcloud_vm.member", "primary_ip"),
					resource.TestCheckResourceAttrPair("dtcloud_lb_member.test", "vm_name", "dtcloud_vm.member", "name"),

					resource.TestCheckResourceAttrPair("data.dtcloud_lb.test", "name", "dtcloud_lb.test", "name"),
					resource.TestCheckResourceAttrPair("data.dtcloud_lb.test", "status", "dtcloud_lb.test", "status"),
					resource.TestCheckTypeSetElemAttrPair("data.dtcloud_lbs.all", "load_balancers.*.id", "dtcloud_lb.test", "id"),
					resource.TestCheckTypeSetElemAttrPair("data.dtcloud_lb_vms.candidates", "vms.*.id", "dtcloud_vm.member", "id"),
				),
			},
			{
				Config: testAccDtcloudLBTreeConfig(name, flavorID, member, "LEAST_CONNECTIONS", 20, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: update("dtcloud_lb_listener.test", "dtcloud_lb_pool.test", "dtcloud_lb_health_monitor.test"),
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_lb_listener.test", "description", "second"),
					resource.TestCheckResourceAttr("dtcloud_lb_pool.test", "lb_algorithm", "LEAST_CONNECTIONS"),
					resource.TestCheckResourceAttr("dtcloud_lb_health_monitor.test", "interval", "20"),
				),
			},
			{
				ResourceName:      "dtcloud_lb_listener.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Header settings are only reported for the protocols that carry them.
				// updated_at moves whenever anything else on the load balancer changes,
				// so the value state recorded at the last apply is already stale.
				ImportStateVerifyIgnore: []string{"insert_headers", "updated_at"},
			},
			{
				ResourceName:      "dtcloud_lb_pool.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Stickiness is not reported back, and updated_at moves with the
				// monitor and member attached after the pool.
				ImportStateVerifyIgnore: []string{"sticky_session", "updated_at"},
			},
			{
				ResourceName:      "dtcloud_lb_health_monitor.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "dtcloud_lb_member.test",
				ImportState:       true,
				ImportStateVerify: true,
				// The member list reports id, name, state and address only.
				ImportStateVerifyIgnore: []string{"name", "weight", "backup", "enabled", "monitor_address", "monitor_port", "protocol_port"},
			},
		},
	})
}

// testAccDtcloudLBBalancingPool_basic builds a listener, its pool and its
// health monitor in the single call this resource makes.
func testAccDtcloudLBBalancingPool_basic(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	resourceName := "dtcloud_lb_balancing_pool.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckLBTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBBalancingPoolConfig(name, flavorID, "ROUND_ROBIN", 10),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccLBBalancingPoolExists),
					resource.TestCheckResourceAttrSet(resourceName, "balancing_pool_id"),
					resource.TestCheckResourceAttrSet(resourceName, "listener_id"),
					resource.TestCheckResourceAttrSet(resourceName, "health_monitor_id"),
					resource.TestCheckResourceAttr(resourceName, "lb_port", "80"),
					resource.TestCheckResourceAttr(resourceName, "backend_protocol_port", "8080"),
					resource.TestCheckResourceAttr(resourceName, "status", "Active"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// Nothing reports a member's port, so member blocks do not survive an import.
				ImportStateVerifyIgnore: []string{"member"},
			},
		},
	})
}

// testAccDtcloudLBBalancingPool_update changes the algorithm and the health
// check timing, which the resource updates through the parts it built.
func testAccDtcloudLBBalancingPool_update(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	resourceName := "dtcloud_lb_balancing_pool.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckLBTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBBalancingPoolConfig(name, flavorID, "ROUND_ROBIN", 10),
				Check:  acctest.CheckExists(resourceName, testAccLBBalancingPoolExists),
			},
			{
				Config: testAccDtcloudLBBalancingPoolConfig(name, flavorID, "LEAST_CONNECTIONS", 20),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "lb_algorithm", "LEAST_CONNECTIONS"),
					resource.TestCheckResourceAttr(resourceName, "interval", "20"),
				),
			},
		},
	})
}

// testAccDtcloudLBListener_insertHeaders has an HTTP listener add headers to
// what it forwards, then add one more in place.
func testAccDtcloudLBListener_insertHeaders(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	resourceName := "dtcloud_lb_listener.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckLBTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBListenerConfig_insertHeaders(name, flavorID, `
    x_forwarded_for = "true"
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccLBListenerExists),
					resource.TestCheckResourceAttr(resourceName, "insert_headers.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "insert_headers.0.x_forwarded_for", "true"),
				),
			},
			{
				Config: testAccDtcloudLBListenerConfig_insertHeaders(name, flavorID, `
    x_forwarded_for  = "true"
    x_forwarded_port = "true"
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "insert_headers.0.x_forwarded_for", "true"),
					resource.TestCheckResourceAttr(resourceName, "insert_headers.0.x_forwarded_port", "true"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// HTTP carries the headers, so they come back. updated_at moves with
				// the load balancer, as in testAccDtcloudLB_tree.
				ImportStateVerifyIgnore: []string{"updated_at"},
			},
		},
	})
}

// testAccDtcloudLBBalancingPool_terminatedHTTPS ends TLS at the load balancer
// with a certificate made for the test, tells the members what the client
// used, and adds a header in place. The certificate is ForceNew and not read
// back, so it is left alone after the create.
func testAccDtcloudLBBalancingPool_terminatedHTTPS(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)
	certificate, privateKey := acctest.RandTLSCert(t, name+".example.com")
	resourceName := "dtcloud_lb_balancing_pool.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckLBTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBBalancingPoolConfig_terminatedHTTPS(name, flavorID, certificate, privateKey, `
    x_forwarded_for   = "true"
    x_forwarded_proto = "true"
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccLBBalancingPoolExists),
					resource.TestCheckResourceAttr(resourceName, "lb_protocol", "TERMINATED_HTTPS"),
					resource.TestCheckResourceAttr(resourceName, "lb_port", "443"),
					resource.TestCheckResourceAttr(resourceName, "status", "Active"),
					resource.TestCheckResourceAttr(resourceName, "insert_headers.0.x_forwarded_for", "true"),
					resource.TestCheckResourceAttr(resourceName, "insert_headers.0.x_forwarded_proto", "true"),
				),
			},
			{
				Config: testAccDtcloudLBBalancingPoolConfig_terminatedHTTPS(name, flavorID, certificate, privateKey, `
    x_forwarded_for   = "true"
    x_forwarded_proto = "true"
    x_forwarded_port  = "true"
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "insert_headers.0.x_forwarded_port", "true"),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// The TLS material is not reported back, nor is a member's port.
				ImportStateVerifyIgnore: []string{"certificate", "private_key", "member"},
			},
		},
	})
}

// Deleting the load balancer takes its listeners with it. Refresh has to drop
// the listener rather than fail on it, so that the plan rebuilds both.
func testAccDtcloudLBListener_disappears_LB(t *testing.T) {
	name := acctest.RandomName("lb")
	flavorID := acctest.LBFlavorID(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckLBTreeDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudLBConfig(name, flavorID, "") + `
resource "dtcloud_lb_listener" "test" {
  lb_id         = dtcloud_lb.test.id
  protocol      = "HTTP"
  protocol_port = 80
}
`,
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists("dtcloud_lb_listener.test", testAccLBListenerExists),
					acctest.CheckResourceDisappears("dtcloud_lb", "dtcloud_lb.test"),
				),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("dtcloud_lb.test", plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction("dtcloud_lb_listener.test", plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

func testAccDtcloudLBTreeConfig(name, flavorID string, member testAccDtcloudLBMember, algorithm string, interval int, description string) string {
	return testAccDtcloudLBConfig(name, flavorID, "") + fmt.Sprintf(`
resource "dtcloud_ssh_key" "member" {
  name       = %[1]q
  public_key = %[2]q
}

resource "dtcloud_vm" "member" {
  name      = %[1]q
  flavor_id = %[3]q
  key_name  = dtcloud_ssh_key.member.name

  network {
    uuid = dtcloud_network.test.id
  }

  block_device {
    boot_index            = 0
    source_type           = "image"
    destination_type      = "volume"
    device_type           = "disk"
    uuid                  = %[4]q
    volume_size           = %[5]d
    volume_type           = %[6]q
    delete_on_termination = true
  }
}

resource "dtcloud_lb_listener" "test" {
  lb_id         = dtcloud_lb.test.id
  protocol      = "HTTP"
  protocol_port = 80
  description   = %[9]q
}

resource "dtcloud_lb_pool" "test" {
  lb_id                 = dtcloud_lb.test.id
  listener_id           = dtcloud_lb_listener.test.listener_id
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080
  lb_algorithm          = %[7]q
}

resource "dtcloud_lb_health_monitor" "test" {
  lb_id               = dtcloud_lb.test.id
  pool_id             = dtcloud_lb_pool.test.pool_id
  type                = "HTTP"
  interval            = %[8]d
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3
  url_path            = "/healthz"
}

resource "dtcloud_lb_member" "test" {
  lb_id             = dtcloud_lb.test.id
  pool_id           = dtcloud_lb_pool.test.pool_id
  address           = dtcloud_vm.member.primary_ip
  compute_server_id = dtcloud_vm.member.id
  protocol_port     = 8080
}

data "dtcloud_lb" "test" {
  id = dtcloud_lb.test.id

  depends_on = [dtcloud_lb_member.test]
}

data "dtcloud_lbs" "all" {
  depends_on = [dtcloud_lb.test]
}

data "dtcloud_lb_vms" "candidates" {
  network_id = dtcloud_network.test.id

  depends_on = [dtcloud_vm.member]
}
`, name, member.publicKey, member.flavorID, member.image.ID, member.image.MinDiskGB, member.policy, algorithm, interval, description)
}

func testAccDtcloudLBBalancingPoolConfig(name, flavorID, algorithm string, interval int) string {
	return testAccDtcloudLBConfig(name, flavorID, "") + fmt.Sprintf(`
resource "dtcloud_lb_balancing_pool" "test" {
  lb_id = dtcloud_lb.test.id

  lb_protocol  = "HTTP"
  lb_port      = 80
  lb_algorithm = %[1]q

  sticky_session        = false
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080

  type                = "HTTP"
  interval            = %[2]d
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3
}
`, algorithm, interval)
}

// headers is the body of the insert_headers block.
func testAccDtcloudLBListenerConfig_insertHeaders(name, flavorID, headers string) string {
	return testAccDtcloudLBConfig(name, flavorID, "") + fmt.Sprintf(`
resource "dtcloud_lb_listener" "test" {
  lb_id         = dtcloud_lb.test.id
  protocol      = "HTTP"
  protocol_port = 80

  insert_headers {
%[1]s  }
}
`, headers)
}

// headers is the body of the insert_headers block.
func testAccDtcloudLBBalancingPoolConfig_terminatedHTTPS(name, flavorID, certificate, privateKey, headers string) string {
	return testAccDtcloudLBConfig(name, flavorID, "") + fmt.Sprintf(`
resource "dtcloud_lb_balancing_pool" "test" {
  lb_id = dtcloud_lb.test.id

  lb_protocol  = "TERMINATED_HTTPS"
  lb_port      = 443
  lb_algorithm = "ROUND_ROBIN"
  certificate  = %[1]q
  private_key  = %[2]q

  sticky_session        = false
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080

  type                = "HTTP"
  interval            = 10
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3

  insert_headers {
%[3]s  }
}
`, certificate, privateKey, headers)
}
