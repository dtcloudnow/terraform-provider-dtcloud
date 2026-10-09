package sweep

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestMain hands over to the framework, which runs the sweepers when -sweep is
// given and the (empty) test set otherwise.
func TestMain(m *testing.M) {
	resource.TestMain(m)
}

// client returns the shared API client, after the same project check the
// acceptance tests run. The framework passes the value of -sweep as region; it
// has to name the region the client is bound to, or the sweep would report a
// clean region it never looked at.
func client(region string) (*dtgo.Client, error) {
	if want := os.Getenv("DTCLOUD_REGION_ID"); region != want {
		return nil, fmt.Errorf("asked to sweep region %q, but DTCLOUD_REGION_ID is %q; run with -sweep=%s",
			region, want, want)
	}
	meta, err := acctest.Meta()
	if err != nil {
		return nil, err
	}
	return meta.DTClient(), nil
}

// isTestResource reports whether a name was given by an acceptance test.
func isTestResource(name string) bool {
	return strings.HasPrefix(name, acctest.ResourcePrefix)
}

// deleteAll deletes every item in ids through del, carrying on past failures so
// that one stuck resource does not shelter the rest. A resource that is already
// gone counts as deleted. names labels the log lines.
func deleteAll(kind string, ids, names []string, del func(id string) error) error {
	var errs []error
	for i, id := range ids {
		log.Printf("[INFO] sweeping %s %s (%s)", kind, names[i], id)
		if err := del(id); err != nil && !dterr.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("deleting %s %s (%s): %w", kind, names[i], id, err))
		}
	}
	log.Printf("[INFO] swept %d of %d %s", len(ids)-len(errs), len(ids), kind)
	return errors.Join(errs...)
}
