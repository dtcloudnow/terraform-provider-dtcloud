package acctest

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// ExistsFunc reads the object behind a state entry back from the API. It
// reports false, with no error, when the API says the object is gone, by the
// same signals the resource's Read takes as "deleted outside Terraform".
type ExistsFunc func(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error)

// CheckExists fails unless the object behind resourceName exists. It asks the
// API rather than trusting state, which the provider under test wrote.
func CheckExists(resourceName string, exists ExistsFunc) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("%s not found in state", resourceName)
		}
		if rs.Primary.ID == "" {
			return fmt.Errorf("%s has no ID in state", resourceName)
		}

		meta, err := Meta()
		if err != nil {
			return err
		}
		found, err := exists(context.Background(), meta.DTClient(), rs)
		if err != nil {
			return fmt.Errorf("reading %s (%s): %w", resourceName, rs.Primary.ID, err)
		}
		if !found {
			return fmt.Errorf("%s (%s) does not exist", resourceName, rs.Primary.ID)
		}
		return nil
	}
}

// CheckDestroy returns a TestCase CheckDestroy that fails if anything of
// typeName left in the final state still exists in the API.
func CheckDestroy(typeName string, exists ExistsFunc) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		meta, err := Meta()
		if err != nil {
			return err
		}
		for name, rs := range s.RootModule().Resources {
			if rs.Type != typeName {
				continue
			}
			found, err := exists(context.Background(), meta.DTClient(), rs)
			if err != nil {
				return fmt.Errorf("checking that %s (%s) was destroyed: %w", name, rs.Primary.ID, err)
			}
			if found {
				return fmt.Errorf("%s (%s) still exists", name, rs.Primary.ID)
			}
		}
		return nil
	}
}

// CheckListNotEmpty fails unless the list attribute attr holds at least one
// element. Read-only catalogues differ between regions, so their tests assert
// presence and shape rather than exact contents.
func CheckListNotEmpty(resourceName, attr string) resource.TestCheckFunc {
	return resource.TestMatchResourceAttr(resourceName, attr+".#", nonZeroCount)
}

var nonZeroCount = regexp.MustCompile(`^[1-9][0-9]*$`)

// CheckResourceDisappears deletes the object behind resourceName through the
// resource's own Delete, as if someone had removed it outside Terraform. Delete
// waits for the object to be gone, so the refresh that follows sees it missing.
//
// The step using it sets ExpectNonEmptyPlan and expects the post-refresh plan
// to create the resource again.
func CheckResourceDisappears(typeName, resourceName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("%s not found in state", resourceName)
		}
		res, ok := dtcloud.Provider().ResourcesMap[typeName]
		if !ok {
			return fmt.Errorf("the provider has no resource type %s", typeName)
		}

		meta, err := Meta()
		if err != nil {
			return err
		}

		// State attributes are already in the flat form ResourceData reads.
		d := res.Data(&sdkterraform.InstanceState{
			ID:         rs.Primary.ID,
			Attributes: rs.Primary.Attributes,
		})
		ctx, cancel := context.WithTimeout(context.Background(), d.Timeout(schema.TimeoutDelete))
		defer cancel()

		if diags := res.DeleteContext(ctx, d, meta); diags.HasError() {
			var msgs []string
			for _, diag := range diags {
				msgs = append(msgs, diag.Summary)
			}
			return fmt.Errorf("deleting %s (%s) outside Terraform: %s",
				resourceName, rs.Primary.ID, strings.Join(msgs, "; "))
		}
		return nil
	}
}
