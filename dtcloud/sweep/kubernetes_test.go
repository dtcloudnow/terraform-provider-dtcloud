package sweep

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_kubernetes_cluster", &resource.Sweeper{
		Name: "dtcloud_kubernetes_cluster",
		F:    sweepKubernetesClusters,
	})
}

// A cluster builds its own machines, volumes and load balancers, under names the
// platform picks, and deleting the cluster takes all of them and its node
// groups with it. So it goes before everything else: its ports sit on a test
// network, and its load balancer on a test router's network.
func sweepKubernetesClusters(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	clusters, _, err := c.Kubernetes.List(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, k := range clusters {
		if isTestResource(k.Name) {
			ids = append(ids, k.Id)
			names = append(names, k.Name)
		}
	}
	if err := deleteAll("Kubernetes clusters", ids, names, func(id string) error {
		_, err := c.Kubernetes.Delete(ctx, id, nil)
		return err
	}); err != nil {
		return err
	}

	// The delete is asynchronous and takes minutes. The sweepers after this one
	// would otherwise meet a network the cluster's ports still sit on, and its
	// nodes, which carry the cluster's name, half way through their own teardown.
	deadline := time.Now().Add(clusterSweepTimeout)
	for {
		clusters, _, err := c.Kubernetes.List(ctx, nil)
		if err != nil {
			return err
		}
		left := 0
		for _, k := range clusters {
			if isTestResource(k.Name) {
				left++
			}
		}
		if left == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d Kubernetes clusters still being deleted after %s", left, clusterSweepTimeout)
		}
		log.Printf("[INFO] waiting for %d Kubernetes clusters to be deleted", left)
		time.Sleep(20 * time.Second)
	}
}

// clusterSweepTimeout matches the resource's own delete timeout.
const clusterSweepTimeout = 30 * time.Minute
