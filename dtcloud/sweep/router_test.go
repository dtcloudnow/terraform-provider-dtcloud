package sweep

import (
	"context"
	"fmt"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// internalInterface is how the interface list marks a private network, as
// opposed to the router's external gateway.
const internalInterface = "Internal interface"

func init() {
	resource.AddTestSweepers("dtcloud_router", &resource.Sweeper{
		Name:         "dtcloud_router",
		Dependencies: []string{"dtcloud_vm", "dtcloud_vpn"},
		F:            sweepRouters,
	})
}

// A router is refused while it still has routes, interfaces or a gateway, so
// each test router is stripped first. Routes go before interfaces, since a
// route's next hop needs the interface it is reached through.
func sweepRouters(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	routers, _, err := c.Router.ListRouters(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, r := range routers {
		if isTestResource(r.Name) {
			ids = append(ids, r.ID)
			names = append(names, r.Name)
		}
	}
	return deleteAll("routers", ids, names, func(id string) error {
		if err := stripRouter(ctx, c, id); err != nil {
			return err
		}
		_, err := c.Router.DeleteRouter(ctx, id, nil)
		return err
	})
}

func stripRouter(ctx context.Context, c *dtgo.Client, id string) error {
	routes, _, err := c.Router.ListRouterStaticRoutes(ctx, id, nil)
	if err != nil && !dterr.IsNotFound(err) {
		return fmt.Errorf("listing routes: %w", err)
	}
	for _, r := range routes {
		params := dtgo.AddStaticRouteToRouterParams{Destination: r.DestinationSubnet, Nexthop: r.NextHop}
		if _, _, err := c.Router.DeleteStaticRouteFromRouter(ctx, id, params, nil); err != nil && !dterr.IsNotFound(err) {
			return fmt.Errorf("removing route %s via %s: %w", r.DestinationSubnet, r.NextHop, err)
		}
	}

	interfaces, _, err := c.Router.ListRouterInterfaces(ctx, id, nil)
	if err != nil && !dterr.IsNotFound(err) {
		return fmt.Errorf("listing interfaces: %w", err)
	}
	for _, iface := range interfaces {
		if iface.Type != internalInterface {
			continue
		}
		params := dtgo.DeleteRouterInterfaceParams{PortID: iface.ID}
		if _, err := c.Router.DeleteRouterInterface(ctx, id, params, nil); err != nil && !dterr.IsNotFound(err) {
			return fmt.Errorf("detaching interface %s: %w", iface.ID, err)
		}
	}

	details, _, err := c.Router.GetRouterDetails(ctx, id, nil)
	if err != nil {
		if dterr.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("reading router: %w", err)
	}
	if details != nil && details.ExternalGatewayInfo.NetworkID != "" {
		if _, _, err := c.Router.DeleteExternalGatewayFromRouter(ctx, id, nil); err != nil && !dterr.IsNotFound(err) {
			return fmt.Errorf("removing the gateway: %w", err)
		}
	}
	return nil
}
