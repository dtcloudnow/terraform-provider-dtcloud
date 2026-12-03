package sweep

import (
	"context"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_security_group", &resource.Sweeper{
		Name:         "dtcloud_security_group",
		Dependencies: []string{"dtcloud_vm"},
		F:            sweepSecurityGroups,
	})
}

// A group's rules go with it, so dtcloud_security_group_rule needs no sweeper
// of its own.
func sweepSecurityGroups(region string) error {
	ctx := context.Background()
	c, err := client(region)
	if err != nil {
		return err
	}

	groups, _, err := c.SecurityGroup.ListSecurityGroups(ctx, nil)
	if err != nil {
		return err
	}
	var ids, names []string
	for _, g := range groups {
		if isTestResource(g.Name) {
			ids = append(ids, g.ID)
			names = append(names, g.Name)
		}
	}
	return deleteAll("security groups", ids, names, func(id string) error {
		_, err := c.SecurityGroup.DeleteSecurityGroup(ctx, id, nil)
		return err
	})
}
