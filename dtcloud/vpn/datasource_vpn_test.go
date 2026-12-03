package vpn_test

import (
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestOfflineDtcloudVPNDataSource_notFound pins that a missing VPN is an error,
// not an empty result.
func TestOfflineDtcloudVPNDataSource_notFound(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + `
data "dtcloud_vpn" "missing" {
  id = "vpn-9999"
}
`,
				ExpectError: regexp.MustCompile(`VPN "vpn-9999" not found`),
			},
		},
	})
}

// TestOfflineDtcloudVPNs_statusFilter pins that the status filter reaches the
// platform in upper case, which is the only case it matches.
func TestOfflineDtcloudVPNs_statusFilter(t *testing.T) {
	api := newFakeVPNAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := vpnConfig(server.URL, defaultArgs()) + `
data "dtcloud_vpns" "down" {
  status     = "down"
  depends_on = [dtcloud_vpn.test]
}

data "dtcloud_vpns" "active" {
  status     = "ACTIVE"
  depends_on = [dtcloud_vpn.test]
}

data "dtcloud_vpns" "all" {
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
					resource.TestCheckResourceAttr("data.dtcloud_vpns.down", "vpns.#", "1"),
					resource.TestCheckResourceAttr("data.dtcloud_vpns.active", "vpns.#", "0"),
					resource.TestCheckResourceAttr("data.dtcloud_vpns.all", "vpns.#", "1"),
					resource.TestCheckResourceAttr("data.dtcloud_vpns.all", "vpns.0.status", "DOWN"),
				),
			},
		},
	})
}
