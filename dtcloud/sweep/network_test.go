package sweep

import (
	"context"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	// A network is refused while a router interface still sits on it.
	resource.AddTestSweepers("dtcloud_network", &resource.Sweeper{
		Name:         "dtcloud_network",
		Dependencies: []string{"dtcloud_vm", "dtcloud_router"},
		F:            sweepNetworks,
	})
}

func sweepNetworks(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	networks, _, err := c.Network.ListNetworks(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, n := range networks {
		if isTestResource(n.Name) {
			ids = append(ids, n.ID)
			names = append(names, n.Name)
		}
	}
	return deleteAll("networks", ids, names, func(id string) error {
		_, err := c.Network.DeleteNetwork(ctx, id, nil)
		return err
	})
}
