package sweep

import (
	"context"
	"errors"
	"log"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// anyVPN fills the VPN id the policy, endpoint-group and service routes carry
// in their path and ignore.
const anyVPN = "-"

func init() {
	resource.AddTestSweepers("dtcloud_vpn", &resource.Sweeper{
		Name: "dtcloud_vpn",
		F:    sweepVPNs,
	})
}

// Deleting a VPN deletes its policies and endpoint groups, and with the
// router's last VPN its VPN service. A delete cut short between those steps
// leaves some of them behind; they are named after the VPN, so the ones a test
// left are found by name afterwards. A router is refused while it still has a
// VPN service, which is why the router sweeper runs after this one.
func sweepVPNs(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	vpns, _, err := c.VPN.ListVPNs(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, v := range vpns {
		if isTestResource(v.Name) {
			ids = append(ids, v.ID)
			names = append(names, v.Name)
		}
	}
	errs := []error{deleteAll("VPNs", ids, names, func(id string) error {
		_, err := c.VPN.DeleteVPN(ctx, id, nil)
		return err
	})}

	errs = append(errs, sweepVPNLeftovers(ctx, c)...)
	return errors.Join(errs...)
}

func sweepVPNLeftovers(ctx context.Context, c *dtgo.Client) []error {
	var errs []error

	if services, _, err := c.VPN.ListVPNServices(ctx, nil); err != nil {
		errs = append(errs, err)
	} else {
		var ids, names []string
		for _, s := range services {
			if isTestResource(s.Name) {
				ids, names = append(ids, s.ID), append(names, s.Name)
			}
		}
		errs = append(errs, deleteAll("VPN services", ids, names, func(id string) error {
			_, err := c.VPN.DeleteVPNService(ctx, anyVPN, id, nil)
			return err
		}))
	}

	if ikes, _, err := c.VPN.ListIKEPolicies(ctx, nil); err != nil {
		errs = append(errs, err)
	} else {
		var ids, names []string
		for _, p := range ikes.IkePolicies {
			if isTestResource(p.Name) {
				ids, names = append(ids, p.ID), append(names, p.Name)
			}
		}
		errs = append(errs, deleteAll("IKE policies", ids, names, func(id string) error {
			_, err := c.VPN.DeleteIKEPolicy(ctx, anyVPN, id, nil)
			return err
		}))
	}

	if ipsecs, _, err := c.VPN.ListIPSECPolicies(ctx, nil); err != nil {
		errs = append(errs, err)
	} else {
		var ids, names []string
		for _, p := range ipsecs.IPSECPolicies {
			if isTestResource(p.Name) {
				ids, names = append(ids, p.ID), append(names, p.Name)
			}
		}
		errs = append(errs, deleteAll("IPsec policies", ids, names, func(id string) error {
			_, err := c.VPN.DeleteIPSECPolicy(ctx, anyVPN, id, nil)
			return err
		}))
	}

	// The endpoint-group listing insists on a router, which it only uses to
	// describe the groups; any router will do.
	routers, _, err := c.Router.ListRouters(ctx, nil)
	if err != nil {
		return append(errs, err)
	}
	if len(routers) == 0 {
		log.Printf("[INFO] no router to list VPN endpoint groups through; skipping them")
		return errs
	}
	opts := struct {
		RouterID string `url:"routerId"`
	}{RouterID: routers[0].ID}
	groups, _, err := c.VPN.ListEndpointPolicies(ctx, opts)
	if err != nil {
		return append(errs, err)
	}
	var ids, names []string
	for _, g := range groups {
		if isTestResource(g.Name) {
			ids, names = append(ids, g.ID), append(names, g.Name)
		}
	}
	return append(errs, deleteAll("VPN endpoint groups", ids, names, func(id string) error {
		_, err := c.VPN.DeleteEndpoint(ctx, anyVPN, id, nil)
		return err
	}))
}
