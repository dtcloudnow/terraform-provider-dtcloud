package sweep

import (
	"context"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_ssh_key", &resource.Sweeper{
		Name:         "dtcloud_ssh_key",
		Dependencies: []string{"dtcloud_vm"},
		F:            sweepSSHKeys,
	})
}

// Keys are addressed by name, so the name is also the id to delete by.
func sweepSSHKeys(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	keys, _, err := c.SSHKeys.List(ctx, nil)
	if err != nil {
		return err
	}
	var names []string
	for _, k := range keys {
		if isTestResource(k.Name) {
			names = append(names, k.Name)
		}
	}
	return deleteAll("ssh keys", names, names, func(name string) error {
		_, err := c.SSHKeys.Delete(ctx, name, nil)
		return err
	})
}
