package router_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// interfaceConfig attaches one network to a router. With an address the attach
// goes through the path that creates a port carrying it; without one, through
// the path that takes the network's first subnet.
func interfaceConfig(endpoint, networkID, address string) string {
	ip := ""
	if address != "" {
		ip = fmt.Sprintf("  ip_address = %q\n", address)
	}
	return bareRouterConfig(endpoint, "tf-acc-router", "net-external", true) + fmt.Sprintf(`
resource "dtcloud_router_interface" "test" {
  router_id  = dtcloud_router.test.id
  network_id = %q
%s}

data "dtcloud_router_interfaces" "test" {
  router_id  = dtcloud_router.test.id
  depends_on = [dtcloud_router_interface.test]
}
`, networkID, ip)
}

// checkInterfacesDetached asserts the platform is left with none.
func checkInterfacesDetached(api *fakeRouterAPI) func(*terraform.State) error {
	return func(s *terraform.State) error {
		api.mu.Lock()
		defer api.mu.Unlock()
		for id, rt := range api.routers {
			if rt.deleted {
				continue
			}
			if len(rt.Interfaces) != 0 {
				return fmt.Errorf("router %s still has %d interfaces after destroy", id, len(rt.Interfaces))
			}
		}
		return nil
	}
}

// TestOfflineDtcloudRouterInterface_destroyAfterDetachedOutside: the
// RouterInterfaceNotFound answer to a detach counts as done, so a destroy from
// stale state does not fail.
func TestOfflineDtcloudRouterInterface_destroyAfterDetachedOutside(t *testing.T) {
	api := newFakeRouterAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkInterfacesDetached(api),
		Steps: []resource.TestStep{
			{
				Config: interfaceConfig(server.URL, "net-private", ""),
				Check: func(*terraform.State) error {
					// Detach behind Terraform's back.
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, rt := range api.routers {
						rt.Interfaces = []*fakeInterface{}
						rt.pendingIfaces = nil
					}
					return nil
				},
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudRouterInterface_lifecycle drives attach → read → re-plan →
// import → detach. The data source reads the same listing, where the two kinds
// of entry sit side by side.
func TestOfflineDtcloudRouterInterface_lifecycle(t *testing.T) {
	api := newFakeRouterAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkInterfacesDetached(api),
		Steps: []resource.TestStep{
			{
				Config: interfaceConfig(server.URL, "net-private", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_router_interface.test", "network_id", "net-private"),
					resource.TestCheckResourceAttr("dtcloud_router_interface.test", "network_name", "private"),
					resource.TestCheckResourceAttr("dtcloud_router_interface.test", "subnet_id", "subnet-private"),
					resource.TestCheckResourceAttr("dtcloud_router_interface.test", "cidr", "10.0.10.0/24"),
					resource.TestCheckResourceAttrSet("dtcloud_router_interface.test", "port_id"),

					// Two entries: the gateway attached at create, carrying a subnet id and no
					// network_id, and this interface, carrying the port id.
					resource.TestCheckResourceAttr("data.dtcloud_router_interfaces.test", "interfaces.#", "2"),
					resource.TestCheckResourceAttr("data.dtcloud_router_interfaces.test", "interfaces.0.type", "External gateway"),
					resource.TestCheckResourceAttr("data.dtcloud_router_interfaces.test", "interfaces.0.id", "subnet-external"),
					resource.TestCheckResourceAttr("data.dtcloud_router_interfaces.test", "interfaces.0.network_id", ""),
					resource.TestCheckResourceAttr("data.dtcloud_router_interfaces.test", "interfaces.1.type", "Internal interface"),
					resource.TestCheckResourceAttrPair(
						"data.dtcloud_router_interfaces.test", "interfaces.1.id",
						"dtcloud_router_interface.test", "port_id"),
				),
			},
			{
				Config:   interfaceConfig(server.URL, "net-private", ""),
				PlanOnly: true,
			},
			{
				ResourceName:      "dtcloud_router_interface.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestOfflineDtcloudRouterInterface_createWaitsForThePort: the attach answers
// with the router, so the port id comes from watching the list. The fake hides
// the new interface for a few reads.
func TestOfflineDtcloudRouterInterface_createWaitsForThePort(t *testing.T) {
	api := newFakeRouterAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkInterfacesDetached(api),
		Steps: []resource.TestStep{
			{
				Config: interfaceConfig(server.URL, "net-private", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						rt := theRouter(api)
						if rt == nil || len(rt.Interfaces) != 1 {
							return fmt.Errorf("expected exactly one interface on the platform")
						}
						want := rt.Interfaces[0].PortID
						got := s.RootModule().Resources["dtcloud_router_interface.test"].Primary.Attributes["port_id"]
						if got != want {
							return fmt.Errorf("port_id is %q, but the platform created port %q", got, want)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudRouterInterface_requestedAddressIsSent: a requested address
// must be sent without an IP version, or the endpoint picks another one.
func TestOfflineDtcloudRouterInterface_requestedAddressIsSent(t *testing.T) {
	api := newFakeRouterAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkInterfacesDetached(api),
		Steps: []resource.TestStep{
			{
				Config: interfaceConfig(server.URL, "net-private", "10.0.10.55"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_router_interface.test", "ip_address", "10.0.10.55"),
					func(s *terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						rt := theRouter(api)
						if rt == nil || len(rt.Interfaces) != 1 {
							return fmt.Errorf("expected exactly one interface on the platform")
						}
						if got := rt.Interfaces[0].IPAddress; got != "10.0.10.55" {
							return fmt.Errorf("the platform gave the interface %q; the requested address was discarded", got)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudRouterInterface_detachWaitsForThePortToGo pins that destroy does
// not return while the interface is still attached. The fake keeps a detached
// one in the listing for several reads.
func TestOfflineDtcloudRouterInterface_detachWaitsForThePortToGo(t *testing.T) {
	api := newFakeRouterAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: interfaceConfig(server.URL, "net-private", ""),
			},
			{
				// Destroying only the interface, so the check below runs
				// against a router that is still there to be inspected.
				Config:  bareRouterConfig(server.URL, "tf-acc-router", "net-external", true),
				Destroy: false,
				Check: func(s *terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					rt := theRouter(api)
					if rt == nil {
						return fmt.Errorf("the router is gone")
					}
					if len(rt.Interfaces) != 0 {
						return fmt.Errorf("terraform returned from the detach with %d interfaces still attached", len(rt.Interfaces))
					}
					return nil
				},
			},
		},
	})
}

// TestOfflineDtcloudRouterInterface_cannotDetachWhileARouteNeedsIt: the
// platform refuses to detach an interface a static route uses, so routes must
// go first -- hence the depends_on in the example and docs.
func TestOfflineDtcloudRouterInterface_cannotDetachWhileARouteNeedsIt(t *testing.T) {
	api := newFakeRouterAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	// The next hop sits on the attached network, which is what pins the
	// interface. The depends_on makes the teardown destroy them in order.
	withRoute := func(address string) string {
		return interfaceConfig(server.URL, "net-private", address) + `
resource "dtcloud_router_static_route" "pinning" {
  router_id   = dtcloud_router.test.id
  destination = "192.168.70.0/24"
  next_hop    = "10.0.10.20"

  depends_on = [dtcloud_router_interface.test]
}
`
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: withRoute(""),
			},
			{
				// Changing the address replaces the interface, so this asks the platform
				// to detach one the route still needs.
				Config:      withRoute("10.0.10.5"),
				ExpectError: regexp.MustCompile(`required by one or more routes`),
			},
		},
	})
}

// TestOfflineDtcloudRouterInterface_concurrentAttachesGetTheirOwnPort: two
// interfaces attached at once must each get their own port; attaches are
// serialised on the router id.
func TestOfflineDtcloudRouterInterface_concurrentAttachesGetTheirOwnPort(t *testing.T) {
	api := newFakeRouterAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := bareRouterConfig(server.URL, "tf-acc-router", "net-external", true) + `
resource "dtcloud_router_interface" "a" {
  router_id  = dtcloud_router.test.id
  network_id = "net-private"
}

resource "dtcloud_router_interface" "b" {
  router_id  = dtcloud_router.test.id
  network_id = "net-private2"
}
`

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      checkInterfacesDetached(api),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(s *terraform.State) error {
					a := s.RootModule().Resources["dtcloud_router_interface.a"]
					b := s.RootModule().Resources["dtcloud_router_interface.b"]
					if a == nil || b == nil {
						return fmt.Errorf("both interfaces should be in state")
					}
					pa, pb := a.Primary.Attributes["port_id"], b.Primary.Attributes["port_id"]
					if pa == "" || pb == "" {
						return fmt.Errorf("port_id is empty: a=%q b=%q", pa, pb)
					}
					if pa == pb {
						return fmt.Errorf("both interfaces adopted port %s; one of them is holding the other's", pa)
					}

					api.mu.Lock()
					defer api.mu.Unlock()
					rt := theRouter(api)
					if rt == nil {
						return fmt.Errorf("the router is gone")
					}
					if len(rt.Interfaces) != 2 {
						return fmt.Errorf("the platform carries %d of the 2 interfaces", len(rt.Interfaces))
					}
					return nil
				},
			},
		},
	})
}
