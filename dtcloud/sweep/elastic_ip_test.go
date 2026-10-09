package sweep

import (
	"context"
	"log"
	"os"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// EnvSweepElasticIPs opts in to deleting unassigned elastic IPs.
const EnvSweepElasticIPs = "DTCLOUD_SWEEP_ELASTIC_IPS"

func init() {
	resource.AddTestSweepers("dtcloud_elastic_ip", &resource.Sweeper{
		Name:         "dtcloud_elastic_ip",
		Dependencies: []string{"dtcloud_vm"},
		F:            sweepElasticIPs,
	})
}

// Elastic IPs carry no name: the create route takes neither a description nor
// tags, so nothing marks one as made by a test. The only sign of a leftover is
// that it is not assigned to anything, and in a project people also use by
// hand that is not enough to delete it. So by default the unassigned addresses
// are only listed. In a project that exists for these tests alone, set
// DTCLOUD_SWEEP_ELASTIC_IPS=1 to release them.
func sweepElasticIPs(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	addresses, _, err := c.FloatingIps.List(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, a := range addresses {
		if a.AssignedID == "" {
			ids = append(ids, a.ID)
			names = append(names, a.IPAddress)
		}
	}

	if os.Getenv(EnvSweepElasticIPs) != "1" {
		for i, id := range ids {
			log.Printf("[INFO] not sweeping unassigned elastic IP %s (%s); set %s=1 to release it",
				names[i], id, EnvSweepElasticIPs)
		}
		return nil
	}
	return deleteAll("elastic IPs", ids, names, func(id string) error {
		_, err := c.FloatingIps.Delete(ctx, id, nil)
		return err
	})
}
