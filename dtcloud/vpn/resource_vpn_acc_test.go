package vpn_test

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

// The peer is an address from a documentation range: nothing answers there,
// so every test VPN rests in DOWN, which is what a VPN whose other side is not
// set up yet looks like.
const (
	testAccPeerAddress = "198.51.100.20"
	testAccPeerMoved   = "198.51.100.21"
)

// resting matches both states a provisioned VPN can rest in.
var resting = regexp.MustCompile(`^(ACTIVE|DOWN)$`)

func testAccDtcloudVPN_basic(t *testing.T) {
	name := acctest.RandomName("vpn")
	externalNetworkID := acctest.ExternalNetworkID(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_vpn", testAccVPNExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVPNConfig(name, externalNetworkID, testAccVPNArgs{}),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVPNExists),
					resource.TestCheckResourceAttr(resourceName, "name", name),
					resource.TestCheckResourceAttrPair(resourceName, "router_id", "dtcloud_router.test", "id"),
					resource.TestMatchResourceAttr(resourceName, "status", resting),
					resource.TestCheckResourceAttrSet(resourceName, "external_ip_address"),
					resource.TestCheckResourceAttr(resourceName, "peer_address", testAccPeerAddress),
					resource.TestCheckResourceAttr(resourceName, "peer_id", testAccPeerAddress),
					resource.TestCheckResourceAttr(resourceName, "initiator", "bi-directional"),
					resource.TestCheckResourceAttr(resourceName, "dpd_action", "hold"),
					resource.TestCheckResourceAttr(resourceName, "local_subnet_ids.#", "1"),
					resource.TestCheckTypeSetElemAttrPair(resourceName, "local_subnet_ids.*", "dtcloud_network.a", "subnet_id"),
					resource.TestCheckResourceAttr(resourceName, "peer_cidrs.#", "1"),
					resource.TestCheckResourceAttrSet(resourceName, "ike_policy.0.id"),
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.name", name+"-ike"),
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.ike_version", "v2"),
					resource.TestCheckResourceAttrSet(resourceName, "ipsec_policy.0.id"),
					resource.TestCheckResourceAttr(resourceName, "ipsec_policy.0.encapsulation_mode", "tunnel"),
					resource.TestCheckResourceAttr(resourceName, "project_id", acctest.TestProjectID()),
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

// testAccDtcloudVPN_update changes everything that can change in place in one
// apply, and moves the peer with peer_id left out, which has to take peer_id
// with it.
func testAccDtcloudVPN_update(t *testing.T) {
	name := acctest.RandomName("vpn")
	renamed := acctest.RandomName("vpn")
	externalNetworkID := acctest.ExternalNetworkID(t)

	updated := testAccVPNArgs{
		name:        renamed,
		psk:         "tf-acc-second-secret",
		peerAddress: testAccPeerMoved,
		localID:     "tf-acc.example.com",
		dpdInterval: 15,
		dpdTimeout:  60,
		bothSubnets: true,
		peerCidr:    "192.168.120.0/24",
	}

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_vpn", testAccVPNExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVPNConfig(name, externalNetworkID, testAccVPNArgs{}),
				Check:  acctest.CheckExists(resourceName, testAccVPNExists),
			},
			{
				Config: testAccDtcloudVPNConfig(name, externalNetworkID, updated),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", renamed),
					resource.TestCheckResourceAttr(resourceName, "peer_address", testAccPeerMoved),
					resource.TestCheckResourceAttr(resourceName, "peer_id", testAccPeerMoved),
					resource.TestCheckResourceAttr(resourceName, "local_id", "tf-acc.example.com"),
					resource.TestCheckResourceAttr(resourceName, "dpd_interval", "15"),
					resource.TestCheckResourceAttr(resourceName, "dpd_timeout", "60"),
					resource.TestCheckResourceAttr(resourceName, "local_subnet_ids.#", "2"),
					resource.TestCheckTypeSetElemAttr(resourceName, "peer_cidrs.*", "192.168.120.0/24"),
					resource.TestMatchResourceAttr(resourceName, "status", resting),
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

// A policy cannot be changed while a VPN uses it, so a policy change is a new VPN.
func testAccDtcloudVPN_policyChangeReplaces(t *testing.T) {
	name := acctest.RandomName("vpn")
	externalNetworkID := acctest.ExternalNetworkID(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_vpn", testAccVPNExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVPNConfig(name, externalNetworkID, testAccVPNArgs{}),
				Check:  acctest.CheckExists(resourceName, testAccVPNExists),
			},
			{
				Config: testAccDtcloudVPNConfig(name, externalNetworkID, testAccVPNArgs{ikeEncryption: "aes-128"}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVPNExists),
					resource.TestCheckResourceAttr(resourceName, "ike_policy.0.encryption_algorithm", "aes-128"),
				),
			},
		},
	})
}

func testAccDtcloudVPN_disappears(t *testing.T) {
	name := acctest.RandomName("vpn")
	externalNetworkID := acctest.ExternalNetworkID(t)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_vpn", testAccVPNExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVPNConfig(name, externalNetworkID, testAccVPNArgs{}),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVPNExists),
					acctest.CheckResourceDisappears("dtcloud_vpn", resourceName),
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

func testAccDtcloudVPNDataSource_basic(t *testing.T) {
	name := acctest.RandomName("vpn")
	externalNetworkID := acctest.ExternalNetworkID(t)
	byID := "data.dtcloud_vpn.test"
	byName := "data.dtcloud_vpns.by_name"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      acctest.CheckDestroy("dtcloud_vpn", testAccVPNExists),
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVPNConfig(name, externalNetworkID, testAccVPNArgs{}) + `
data "dtcloud_vpn" "test" {
  id = dtcloud_vpn.test.id
}

data "dtcloud_vpns" "by_name" {
  name       = dtcloud_vpn.test.name
  depends_on = [dtcloud_vpn.test]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(byID, "router_id", resourceName, "router_id"),
					resource.TestCheckResourceAttrPair(byID, "external_ip_address", resourceName, "external_ip_address"),
					resource.TestCheckResourceAttrPair(byID, "peer_id", resourceName, "peer_id"),
					resource.TestCheckResourceAttrPair(byID, "ike_policy.0.id", resourceName, "ike_policy.0.id"),
					resource.TestCheckResourceAttrPair(byID, "local_endpoint_group_id", resourceName, "local_endpoint_group_id"),
					resource.TestCheckNoResourceAttr(byID, "psk"),
					resource.TestCheckResourceAttr(byName, "vpns.#", "1"),
					resource.TestCheckResourceAttrPair(byName, "vpns.0.id", resourceName, "id"),
					resource.TestCheckResourceAttrPair(byName, "vpns.0.ipsec_policy_id", resourceName, "ipsec_policy.0.id"),
				),
			},
		},
	})
}

// testAccVPNExists follows the resource's Read: a 404 and an answer without an
// id both mean the VPN is gone.
func testAccVPNExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.VPN.GetVPNDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.Details.ID != "", nil
}

// testAccVPNArgs varies the VPN between steps; the zero value is the first
// configuration.
type testAccVPNArgs struct {
	name          string
	psk           string
	peerAddress   string
	localID       string
	dpdInterval   int
	dpdTimeout    int
	bothSubnets   bool
	peerCidr      string
	ikeEncryption string
}

// testAccDtcloudVPNConfig builds the VPN on a router of its own with two
// networks attached. The VPN depends on the interfaces: its local subnets have
// to be on the router when it is created, and it has to be gone before they
// are detached.
func testAccDtcloudVPNConfig(name, externalNetworkID string, a testAccVPNArgs) string {
	vpnName := name
	if a.name != "" {
		vpnName = a.name
	}
	psk := "tf-acc-first-secret"
	if a.psk != "" {
		psk = a.psk
	}
	peer := testAccPeerAddress
	if a.peerAddress != "" {
		peer = a.peerAddress
	}
	peerCidr := "192.168.110.0/24"
	if a.peerCidr != "" {
		peerCidr = a.peerCidr
	}
	ikeEncryption := "aes-256"
	if a.ikeEncryption != "" {
		ikeEncryption = a.ikeEncryption
	}
	subnets := "[dtcloud_network.a.subnet_id]"
	if a.bothSubnets {
		subnets = "[dtcloud_network.a.subnet_id, dtcloud_network.b.subnet_id]"
	}
	optional := ""
	if a.localID != "" {
		optional += fmt.Sprintf("  local_id     = %q\n", a.localID)
	}
	if a.dpdInterval != 0 {
		optional += fmt.Sprintf("  dpd_interval = %d\n  dpd_timeout  = %d\n", a.dpdInterval, a.dpdTimeout)
	}

	return fmt.Sprintf(`
resource "dtcloud_router" "test" {
  name                = %[1]q
  external_network_id = %[2]q
}

resource "dtcloud_network" "a" {
  name = "%[1]s-a"
  cidr = "10.40.0.0/24"
}

resource "dtcloud_network" "b" {
  name = "%[1]s-b"
  cidr = "10.41.0.0/24"
}

resource "dtcloud_router_interface" "a" {
  router_id  = dtcloud_router.test.id
  network_id = dtcloud_network.a.id
}

resource "dtcloud_router_interface" "b" {
  router_id  = dtcloud_router.test.id
  network_id = dtcloud_network.b.id
}

resource "dtcloud_vpn" "test" {
  name         = %[3]q
  router_id    = dtcloud_router.test.id
  peer_address = %[4]q
  psk          = %[5]q
%[6]s
  local_subnet_ids = %[7]s
  peer_cidrs       = [%[8]q]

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

  depends_on = [dtcloud_router_interface.a, dtcloud_router_interface.b]
}
`, name, externalNetworkID, vpnName, peer, psk, optional, subnets, peerCidr, ikeEncryption)
}
