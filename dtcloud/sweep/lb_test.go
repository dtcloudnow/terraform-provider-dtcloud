package sweep

import (
	"context"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_lb", &resource.Sweeper{
		Name:         "dtcloud_lb",
		Dependencies: []string{"dtcloud_kubernetes_cluster"},
		F:            sweepLoadBalancers,
	})
}

// Deleting a load balancer takes its listeners, pools, members and health
// monitors with it, so none of them needs a sweeper of its own. It goes first:
// its members point at VMs, and its address sits on a network.
func sweepLoadBalancers(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	lbs, _, err := c.LoadBalancer.ListLoadBalancers(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, lb := range lbs {
		if isTestResource(lb.Name) {
			ids = append(ids, lb.ID)
			names = append(names, lb.Name)
		}
	}
	return deleteAll("load balancers", ids, names, func(id string) error {
		_, err := c.LoadBalancer.DeleteLoadBalancer(ctx, id, nil)
		return err
	})
}
