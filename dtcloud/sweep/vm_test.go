package sweep

import (
	"context"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_vm", &resource.Sweeper{
		Name:         "dtcloud_vm",
		Dependencies: []string{"dtcloud_lb"},
		F:            sweepVMs,
	})
}

// Deleting a machine detaches whatever was attached to it, so extra volumes and
// interfaces need no sweeper of their own; the volumes themselves go with the
// volume sweeper, which runs after this one.
func sweepVMs(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	vms, _, err := c.VirtualMachine.ListVirtualMachines(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, v := range vms {
		if isTestResource(v.Name) {
			ids = append(ids, v.ID)
			names = append(names, v.Name)
		}
	}
	return deleteAll("VMs", ids, names, func(id string) error {
		_, err := c.VirtualMachine.DeleteVm(ctx, id, nil)
		return err
	})
}
