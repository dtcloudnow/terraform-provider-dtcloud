package vpn_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const resourceName = "dtcloud_vpn.test"

// vpnArgs is one configuration of the resource. Empty optional fields are
// left out of the configuration.
type vpnArgs struct {
	name        string
	routerID    string
	peerAddress string
	peerID      string
	localID     string
	psk         string
	initiator   string
	dpdInterval int
	dpdTimeout  int
	localSubnet []string
	peerCidrs   []string
	ikeEnc      string
}

func defaultArgs() vpnArgs {
	return vpnArgs{
		name:        "tf-acc-vpn",
		routerID:    "router-1",
		peerAddress: "198.51.100.7",
		psk:         "first-secret",
		localSubnet: []string{"subnet-a"},
		peerCidrs:   []string{"192.168.10.0/24"},
		ikeEnc:      "aes-256",
	}
}

func hclList(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, s := range items {
		quoted = append(quoted, fmt.Sprintf("%q", s))
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func (a vpnArgs) hcl(label string) string {
	var optional strings.Builder
	if a.peerID != "" {
		fmt.Fprintf(&optional, "  peer_id      = %q\n", a.peerID)
	}
	if a.localID != "" {
		fmt.Fprintf(&optional, "  local_id     = %q\n", a.localID)
	}
	if a.initiator != "" {
		fmt.Fprintf(&optional, "  initiator    = %q\n", a.initiator)
	}
	if a.dpdInterval != 0 {
		fmt.Fprintf(&optional, "  dpd_interval = %d\n", a.dpdInterval)
	}
	if a.dpdTimeout != 0 {
		fmt.Fprintf(&optional, "  dpd_timeout  = %d\n", a.dpdTimeout)
	}
	return fmt.Sprintf(`
resource "dtcloud_vpn" %[1]q {
  name         = %[2]q
  router_id    = %[3]q
  peer_address = %[4]q
  psk          = %[5]q
%[6]s
  local_subnet_ids = %[7]s
  peer_cidrs       = %[8]s

  ike_policy {
    auth_algorithm       = "sha256"
    encryption_algorithm = %[9]q
    pfs                  = "group14"
    ike_version          = "v2"
  }

  ipsec_policy {
    auth_algorithm       = "sha256"
    encryption_algorithm = "aes-256"
    pfs                  = "group14"
  }
}
`, label, a.name, a.routerID, a.peerAddress, a.psk, optional.String(),
		hclList(a.localSubnet), hclList(a.peerCidrs), a.ikeEnc)
}

func vpnConfig(endpoint string, a vpnArgs) string {
	return acctest.ProviderConfig(endpoint) + a.hcl("test")
}

// checkEverythingGone asserts the VPNs are gone, and with them everything the
// platform created for them.
func checkEverythingGone(api *fakeVPNAPI) func(*terraform.State) error {
	return func(*terraform.State) error {
		api.mu.Lock()
		defer api.mu.Unlock()
		left := map[string]int{
			"VPNs":            len(api.conns),
			"endpoint groups": len(api.groups),
			"IKE policies":    len(api.ikes),
			"IPsec policies":  len(api.ipsecs),
			"VPN services":    len(api.services),
		}
		for kind, n := range left {
			if n != 0 {
				return fmt.Errorf("%d %s left behind after destroy", n, kind)
			}
		}
		return nil
	}
}

// checkCounts asserts how many of each object the platform holds.
func checkCounts(api *fakeVPNAPI, conns, groups, ikes, services int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		api.mu.Lock()
		defer api.mu.Unlock()
		if len(api.conns) != conns || len(api.groups) != groups || len(api.ikes) != ikes || len(api.services) != services {
			return fmt.Errorf("platform holds %d VPNs, %d endpoint groups, %d IKE policies, %d services; want %d, %d, %d, %d",
				len(api.conns), len(api.groups), len(api.ikes), len(api.services), conns, groups, ikes, services)
		}
		return nil
	}
}

// TestOfflineDtcloudVPN_lifecycle drives create → read → re-plan → import →
// destroy, with both data sources reading along.
func TestOfflineDtcloudVPN_lifecycle(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	args := defaultArgs()
	args.localSubnet = []string{"subnet-b", "subnet-a"}
	args.peerCidrs = []string{"192.168.10.0/24", "192.168.20.0/24"}

	config := vpnConfig(server.URL, args) + `
data "dtcloud_vpn" "test" {
  id = dtcloud_vpn.test.id
}

data "dtcloud_vpns" "by_name" {
  name       = dtcloud_vpn.test.name
  depends_on = [dtcloud_vpn.test]
}
`

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", "tf-acc-vpn"),
					resource.TestCheckResourceAttr(resourceName, "router_id", "router-1"),
					resource.TestCheckResourceAttr(resourceName, "status", "DOWN"),
					resource.TestCheckResourceAttr(resourceName, "external_ip_address", fakeExternalIP),
					// Left out, the identity is the peer's address.
					resource.TestCheckResourceAttr(resourceName, "peer_id", "198.51.100.7"),
					resource.TestCheckResourceAttr(resourceName, "local_id", ""),
					resource.TestCheckResourceAttr(resourceName, "initiator", "bi-directional"),
					resource.TestCheckResourceAttr(resourceName, "dpd_action", "hold"),
					resource.TestCheckResourceAttr(resourceName, "dpd_interval", "30"),
					resource.TestCheckResourceAttr(resourceName, "dpd_timeout", "120"),
					resource.TestCheckResourceAttr(resourceName, "mtu", "1500"),
					resource.TestCheckResourceAttr(resourceName, "route_mode", "static"),
					// The ids come from the endpoint group: the endpoints route only
					// reports network names and CIDRs.
					resource.TestCheckResourceAttr(resourceName, "local_subnet_ids.#", "2"),
					resource.TestCheckTypeSetElemAttr(resourceName, "local_subnet_ids.*", "subnet-a"),
					resource.TestCheckTypeSetElemAttr(resourceName, "local_subnet_ids.*", "subnet-b"),
					resource.TestCheckResourceAttr(resourceName, "peer_cidrs.#", "2"),
					resource.TestCheckTypeSetElemAttr(resourceName, "peer_cidrs.*", "192.168.20.0/24"),
					resource.TestCheckResourceAttrSet(resourceName, "local_endpoint_group_id"),
					resource.TestCheckResourceAttrSet(resourceName, "peer_endpoint_group_id"),
					resource.TestCheckResourceAttrSet(resourceName, "ike_policy.0.id"),
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.name", "tf-acc-vpn-ike"),
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.ike_version", "v2"),
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.lifetime", "3600"),
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.phase1_negotiation_mode", "main"),
					resource.TestCheckResourceAttr(resourceName, "ipsec_policy.0.name", "tf-acc-vpn-ipsec"),
					resource.TestCheckResourceAttr(resourceName, "ipsec_policy.0.pfs", "group14"),
					resource.TestCheckResourceAttr(resourceName, "ipsec_policy.0.encapsulation_mode", "tunnel"),
					resource.TestCheckResourceAttr(resourceName, "ipsec_policy.0.transform_protocol", "esp"),

					resource.TestCheckResourceAttrPair("data.dtcloud_vpn.test", "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair("data.dtcloud_vpn.test", "router_id", resourceName, "router_id"),
					resource.TestCheckResourceAttrPair("data.dtcloud_vpn.test", "external_ip_address", resourceName, "external_ip_address"),
					resource.TestCheckResourceAttrPair("data.dtcloud_vpn.test", "ike_policy.0.id", resourceName, "ike_policy.0.id"),
					resource.TestCheckResourceAttr("data.dtcloud_vpn.test", "local_subnet_ids.#", "2"),
					// The data source does not hand out the secret.
					resource.TestCheckNoResourceAttr("data.dtcloud_vpn.test", "psk"),

					resource.TestCheckResourceAttr("data.dtcloud_vpns.by_name", "vpns.#", "1"),
					resource.TestCheckResourceAttrPair("data.dtcloud_vpns.by_name", "vpns.0.id", resourceName, "id"),
					resource.TestCheckResourceAttr("data.dtcloud_vpns.by_name", "vpns.0.peer_address", "198.51.100.7"),
					resource.TestCheckResourceAttr("data.dtcloud_vpns.by_name", "vpns.0.local_endpoint_group_name", "tf-acc-vpn-local"),
					resource.TestCheckResourceAttr("data.dtcloud_vpns.by_name", "vpns.0.ike_policy_name", "tf-acc-vpn-ike"),

					checkCounts(api, 1, 2, 1, 1),
				),
			},
			{
				Config:   config,
				PlanOnly: true,
			},
			{
				// Everything round-trips, the pre-shared key included.
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestOfflineDtcloudVPN_createWaitsForProvisioning pins that create does not
// return while the VPN is PENDING_CREATE. Nothing here updates, so no second
// wait could settle the status behind this one.
func TestOfflineDtcloudVPN_createWaitsForProvisioning(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config: vpnConfig(server.URL, defaultArgs()),
				Check:  resource.TestCheckResourceAttr(resourceName, "status", "DOWN"),
			},
		},
	})
}

// TestOfflineDtcloudVPN_updateInPlace changes everything that can change
// without a new VPN, in one apply. The platform refuses an update while the VPN
// is still settling, so this also pins the create wait.
func TestOfflineDtcloudVPN_updateInPlace(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	updated := defaultArgs()
	updated.name = "tf-acc-vpn-renamed"
	updated.psk = "second-secret"
	updated.localID = "edge.example.com"
	updated.initiator = "response-only"
	updated.dpdInterval = 10
	updated.dpdTimeout = 50
	updated.localSubnet = []string{"subnet-a", "subnet-b"}
	updated.peerCidrs = []string{"192.168.30.0/24"}

	var firstID string
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config: vpnConfig(server.URL, defaultArgs()),
				Check: func(s *terraform.State) error {
					firstID = s.RootModule().Resources[resourceName].Primary.ID
					return nil
				},
			},
			{
				Config: vpnConfig(server.URL, updated),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						if id := s.RootModule().Resources[resourceName].Primary.ID; id != firstID {
							return fmt.Errorf("the VPN was replaced (%s -> %s); it should have been updated", firstID, id)
						}
						return nil
					},
					resource.TestCheckResourceAttr(resourceName, "name", "tf-acc-vpn-renamed"),
					resource.TestCheckResourceAttr(resourceName, "psk", "second-secret"),
					resource.TestCheckResourceAttr(resourceName, "local_id", "edge.example.com"),
					resource.TestCheckResourceAttr(resourceName, "initiator", "response-only"),
					resource.TestCheckResourceAttr(resourceName, "dpd_interval", "10"),
					resource.TestCheckResourceAttr(resourceName, "dpd_timeout", "50"),
					resource.TestCheckResourceAttr(resourceName, "local_subnet_ids.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "peer_cidrs.#", "1"),
					resource.TestCheckTypeSetElemAttr(resourceName, "peer_cidrs.*", "192.168.30.0/24"),
					// The update made new endpoint groups and the platform dropped the old.
					checkCounts(api, 1, 2, 1, 1),
					func(*terraform.State) error {
						if api.updates != 1 {
							return fmt.Errorf("%d update requests, want 1", api.updates)
						}
						return nil
					},
				),
			},
			{
				Config:   vpnConfig(server.URL, updated),
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudVPN_unchangedSideIsNotSent pins that an endpoint group is
// only sent when its side changed. Sending one makes the platform build a new
// group and delete the old, for nothing.
func TestOfflineDtcloudVPN_unchangedSideIsNotSent(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	renamed := defaultArgs()
	renamed.name = "tf-acc-vpn-2"

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{Config: vpnConfig(server.URL, defaultArgs())},
			{
				Config: vpnConfig(server.URL, renamed),
				Check: func(*terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					body := api.updateBodies[len(api.updateBodies)-1]
					for _, key := range []string{"localEndPoint", "remoteEndPoint"} {
						if _, ok := body[key]; ok {
							return fmt.Errorf("a rename sent %s, which rebuilds that endpoint group", key)
						}
					}
					return nil
				},
			},
		},
	})
}

// TestOfflineDtcloudVPN_peerIDFollowsPeerAddress pins the default of peer_id:
// left out, it is the peer's address, and it moves with the address. Keeping
// the old value would send the new peer its predecessor's identity, and the
// tunnel would never come up.
func TestOfflineDtcloudVPN_peerIDFollowsPeerAddress(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	moved := defaultArgs()
	moved.peerAddress = "198.51.100.99"
	named := moved
	named.peerID = "branch-gw"

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config: vpnConfig(server.URL, defaultArgs()),
				Check:  resource.TestCheckResourceAttr(resourceName, "peer_id", "198.51.100.7"),
			},
			{
				Config: vpnConfig(server.URL, moved),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "peer_address", "198.51.100.99"),
					resource.TestCheckResourceAttr(resourceName, "peer_id", "198.51.100.99"),
				),
			},
			{
				Config: vpnConfig(server.URL, named),
				Check:  resource.TestCheckResourceAttr(resourceName, "peer_id", "branch-gw"),
			},
			{
				// Taking it out again goes back to the address.
				Config: vpnConfig(server.URL, moved),
				Check:  resource.TestCheckResourceAttr(resourceName, "peer_id", "198.51.100.99"),
			},
			{
				Config:   vpnConfig(server.URL, moved),
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudVPN_policyChangeReplaces pins that a policy change builds a
// new VPN, and that the old one's policies go with it.
func TestOfflineDtcloudVPN_policyChangeReplaces(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	changed := defaultArgs()
	changed.ikeEnc = "aes-128"

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{Config: vpnConfig(server.URL, defaultArgs())},
			{
				Config: vpnConfig(server.URL, changed),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.encryption_algorithm", "aes-128"),
					checkCounts(api, 1, 2, 1, 1),
				),
			},
		},
	})
}

// TestOfflineDtcloudVPN_routerChangeReplaces pins that moving the VPN to
// another router replaces it, and that the first router's VPN service is
// removed with its last VPN.
func TestOfflineDtcloudVPN_routerChangeReplaces(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	moved := defaultArgs()
	moved.routerID = "router-2"
	moved.localSubnet = []string{"subnet-c"}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{Config: vpnConfig(server.URL, defaultArgs())},
			{
				Config: vpnConfig(server.URL, moved),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "router_id", "router-2"),
					checkCounts(api, 1, 2, 1, 1),
					func(*terraform.State) error {
						for _, svc := range api.services {
							if svc.RouterID != "router-2" {
								return fmt.Errorf("the VPN service of %s outlived its last VPN", svc.RouterID)
							}
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudVPN_clearingLocalIDReplaces pins the one argument that
// cannot be cleared in place: the update endpoint reads an empty local_id as
// "leave it alone".
func TestOfflineDtcloudVPN_clearingLocalIDReplaces(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	withID := defaultArgs()
	withID.localID = "edge.example.com"

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{Config: vpnConfig(server.URL, withID)},
			{
				Config: vpnConfig(server.URL, defaultArgs()),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "local_id", ""),
			},
			{
				Config:   vpnConfig(server.URL, defaultArgs()),
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudVPN_sharedServiceOutlivesTheFirstVPN creates two VPNs on
// one router in the same apply. They have to share the router's VPN service,
// and destroying one must leave it for the other.
func TestOfflineDtcloudVPN_sharedServiceOutlivesTheFirstVPN(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	second := defaultArgs()
	second.name = "tf-acc-vpn-b"
	second.peerAddress = "198.51.100.8"
	second.peerCidrs = []string{"192.168.40.0/24"}

	both := acctest.ProviderConfig(server.URL) + defaultArgs().hcl("test") + second.hcl("second")
	one := acctest.ProviderConfig(server.URL) + second.hcl("second")

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config: both,
				Check:  checkCounts(api, 2, 4, 2, 1),
			},
			{
				Config: one,
				Check: resource.ComposeAggregateTestCheckFunc(
					checkCounts(api, 1, 2, 1, 1),
					resource.TestCheckResourceAttr("dtcloud_vpn.second", "external_ip_address", fakeExternalIP),
				),
			},
		},
	})
}

// TestOfflineDtcloudVPN_writesAreSerialised runs writes side by side in one
// apply while the fake leaves the platform's gaps open between their steps.
// Without the write lock, the update's clean-up deletes the endpoint groups the
// second VPN's create has just built, and the delete removes the router's VPN
// service while the third VPN's create is about to reuse it.
func TestOfflineDtcloudVPN_writesAreSerialised(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	first := defaultArgs()
	firstUpdated := first
	firstUpdated.peerCidrs = []string{"192.168.50.0/24"}

	// On another router, so the update's clean-up is the only thing it shares.
	second := defaultArgs()
	second.name = "tf-acc-vpn-b"
	second.routerID = "router-2"
	second.localSubnet = []string{"subnet-c"}

	// On the first VPN's router, which loses its last VPN in the same apply.
	third := defaultArgs()
	third.name = "tf-acc-vpn-c"
	third.peerAddress = "198.51.100.9"

	cfg := func(parts ...string) string {
		return acctest.ProviderConfig(server.URL) + strings.Join(parts, "")
	}
	openGaps := func() {
		api.mu.Lock()
		api.raceWindow = 300 * time.Millisecond
		api.mu.Unlock()
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{Config: cfg(first.hcl("test"))},
			{
				PreConfig: openGaps,
				Config:    cfg(firstUpdated.hcl("test"), second.hcl("second")),
				Check:     checkCounts(api, 2, 4, 2, 2),
			},
			{
				Config: cfg(second.hcl("second"), third.hcl("third")),
				Check:  checkCounts(api, 2, 4, 2, 2),
			},
		},
	})
}

// TestOfflineDtcloudVPN_disappears deletes the VPN behind Terraform's back. The
// refresh has to drop it from state and the plan has to create it again.
func TestOfflineDtcloudVPN_disappears(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config: vpnConfig(server.URL, defaultArgs()),
				Check: func(s *terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					delete(api.conns, s.RootModule().Resources[resourceName].Primary.ID)
					// What the platform's delete would have taken with it.
					api.groups = map[string]*fakeGroup{}
					api.ikes = map[string]*fakePolicy{}
					api.ipsecs = map[string]*fakePolicy{}
					api.services = map[string]*fakeService{}
					return nil
				},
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

// TestOfflineDtcloudVPN_routerWithoutGateway pins that a router with no gateway
// is reported as such, before anything is created. The platform's own error
// for it is about an empty service id.
func TestOfflineDtcloudVPN_routerWithoutGateway(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	args := defaultArgs()
	args.routerID = "router-nogw"

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config:      vpnConfig(server.URL, args),
				ExpectError: regexp.MustCompile(`has no external gateway`),
			},
		},
	})
	if api.creates != 0 {
		t.Errorf("%d create requests were sent for a router without a gateway", api.creates)
	}
}

// TestOfflineDtcloudVPN_unattachedSubnet passes the platform's refusal of a
// subnet that is not on the router through.
func TestOfflineDtcloudVPN_unattachedSubnet(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	args := defaultArgs()
	args.localSubnet = []string{"subnet-c"}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkEverythingGone(api),
		Steps: []resource.TestStep{
			{
				Config:      vpnConfig(server.URL, args),
				ExpectError: regexp.MustCompile(`Subnet subnet-c is not connected to Router router-1`),
			},
		},
	})
}

// TestOfflineDtcloudVPN_planTimeValidation pins the mistakes caught at plan,
// before anything reaches the platform.
func TestOfflineDtcloudVPN_planTimeValidation(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	dpd := defaultArgs()
	dpd.dpdInterval, dpd.dpdTimeout = 60, 60
	longName := defaultArgs()
	longName.name = strings.Repeat("a", 217)
	badCIDR := defaultArgs()
	badCIDR.peerCidrs = []string{"192.168.10.0"}
	badInitiator := defaultArgs()
	badInitiator.initiator = "always"

	steps := []resource.TestStep{
		{Config: vpnConfig(server.URL, dpd), PlanOnly: true, ExpectError: regexp.MustCompile(`dpd_timeout \(60\) must be greater than dpd_interval \(60\)`)},
		{Config: vpnConfig(server.URL, longName), PlanOnly: true, ExpectError: regexp.MustCompile(`expected length of name to be in the range \(1 - 216\)`)},
		{Config: vpnConfig(server.URL, badCIDR), PlanOnly: true, ExpectError: regexp.MustCompile(`valid CIDR`)},
		{Config: vpnConfig(server.URL, badInitiator), PlanOnly: true, ExpectError: regexp.MustCompile(`expected initiator to be one of`)},
	}
	for i, step := range steps {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProviderFactories: acctest.ProviderFactories(),
				Steps:             []resource.TestStep{step},
			})
		})
	}
	if api.creates != 0 {
		t.Errorf("%d create requests were sent for configurations that should fail at plan", api.creates)
	}
}
