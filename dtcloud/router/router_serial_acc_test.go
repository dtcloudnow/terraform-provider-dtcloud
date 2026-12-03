package router_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
)

// TestAccDtcloudRouter_serial runs every router test one at a time. Each one
// creates a router, and a project is allowed only a handful: run in parallel
// they ran into the quota.
func TestAccDtcloudRouter_serial(t *testing.T) {
	t.Parallel()

	acctest.RunSerialTests(t, map[string]func(t *testing.T){
		"Router_basic":                  testAccDtcloudRouter_basic,
		"Router_update":                 testAccDtcloudRouter_update,
		"Router_disappears":             testAccDtcloudRouter_disappears,
		"RouterInterface_basic":         testAccDtcloudRouterInterface_basic,
		"RouterInterface_forceNew":      testAccDtcloudRouterInterface_forceNew,
		"RouterInterface_ipAddress":     testAccDtcloudRouterInterface_ipAddress,
		"RouterInterface_disappears":    testAccDtcloudRouterInterface_disappears,
		"RouterStaticRoute_basic":       testAccDtcloudRouterStaticRoute_basic,
		"RouterStaticRoute_update":      testAccDtcloudRouterStaticRoute_update,
		"RouterStaticRoute_disappears":  testAccDtcloudRouterStaticRoute_disappears,
		"RouterDataSource_basic":        testAccDtcloudRouterDataSource_basic,
		"Router_upgradeFromLastRelease": testAccDtcloudRouter_upgradeFromLastRelease,
	})
}
