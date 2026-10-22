package vpn_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
)

// TestAccDtcloudVPN_serial runs every VPN test one at a time. Each one builds a
// router of its own, and a project is allowed only a handful: run in parallel
// they would run into the quota, and with the router tests besides.
func TestAccDtcloudVPN_serial(t *testing.T) {
	t.Parallel()

	acctest.RunSerialTests(t, map[string]func(t *testing.T){
		"VPN_basic":                testAccDtcloudVPN_basic,
		"VPN_update":               testAccDtcloudVPN_update,
		"VPN_policyChangeReplaces": testAccDtcloudVPN_policyChangeReplaces,
		"VPN_disappears":           testAccDtcloudVPN_disappears,
		"VPNDataSource_basic":      testAccDtcloudVPNDataSource_basic,
	})
}
