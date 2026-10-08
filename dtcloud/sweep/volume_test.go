package sweep

import (
	"context"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_snapshot", &resource.Sweeper{
		Name: "dtcloud_snapshot",
		F:    sweepSnapshots,
	})

	// Deleting a volume takes its snapshots with it, but sweeping snapshots
	// first also catches one left on a volume that was not named by a test.
	resource.AddTestSweepers("dtcloud_volume", &resource.Sweeper{
		Name:         "dtcloud_volume",
		Dependencies: []string{"dtcloud_vm", "dtcloud_snapshot"},
		F:            sweepVolumes,
	})
}

func sweepSnapshots(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	snapshots, _, err := c.Snapshot.ListSnapshots(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, s := range snapshots.Snapshots {
		if isTestResource(s.Name) {
			ids = append(ids, s.ID)
			names = append(names, s.Name)
		}
	}
	return deleteAll("snapshots", ids, names, func(id string) error {
		_, err := c.Snapshot.DeleteSnapshot(ctx, id, nil)
		return err
	})
}

// An attached volume cannot be deleted. Test volumes are only ever attached to
// test VMs, which the VM sweeper removes first once it exists.
func sweepVolumes(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	volumes, _, err := c.Volume.ListVolumes(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, v := range volumes {
		if isTestResource(v.Name) {
			ids = append(ids, v.ID)
			names = append(names, v.Name)
		}
	}
	return deleteAll("volumes", ids, names, func(id string) error {
		_, err := c.Volume.DeleteVolume(ctx, id, nil)
		return err
	})
}
