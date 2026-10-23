package objectstorage_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func accessKeyConfig(endpoint string, serviceID int) string {
	// The key needs no s3 block: it is created through the DT Cloud API.
	return acctest.ProviderConfig(endpoint) + fmt.Sprintf(`
resource "dtcloud_s3_access_key" "loki" {
  service_id = %d
}
`, serviceID)
}

// TestOfflineDtcloudS3AccessKey_basic: the key is created, waited for until the
// storage accepts it, and deleted with the resource.
func TestOfflineDtcloudS3AccessKey_basic(t *testing.T) {
	api := newFakeS3()
	api.keyDelay = 2
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			for id := range api.keys {
				if strings.HasPrefix(id, "FAKEKEY") {
					return fmt.Errorf("key %s still exists after destroy", id)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: accessKeyConfig(server.URL, 5450),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_s3_access_key.loki", "id", "5450:FAKEKEY0001"),
					resource.TestCheckResourceAttr("dtcloud_s3_access_key.loki", "access_key", "FAKEKEY0001"),
					resource.TestCheckResourceAttr("dtcloud_s3_access_key.loki", "secret_key", "fake-secret-1"),
					resource.TestCheckResourceAttr("dtcloud_s3_access_key.loki", "endpoint", server.URL),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.pending["FAKEKEY0001"] != 0 {
							return fmt.Errorf("create returned before the storage accepted the key")
						}
						return nil
					},
				),
			},
			{Config: accessKeyConfig(server.URL, 5450), PlanOnly: true},
		},
	})
}

// TestOfflineDtcloudS3AccessKey_deletedOutside: the listing names one key per
// account, so a deleted key is found by the storage refusing it.
func TestOfflineDtcloudS3AccessKey_deletedOutside(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	config := accessKeyConfig(server.URL, 5450)
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					api.mu.Lock()
					delete(api.keys, "FAKEKEY0001")
					api.mu.Unlock()
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudS3AccessKey_serviceGone: a key whose service was cancelled
// is gone with it, and a destroy still succeeds.
func TestOfflineDtcloudS3AccessKey_serviceGone(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	config := accessKeyConfig(server.URL, 5450)
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					api.mu.Lock()
					delete(api.services, 5450)
					api.mu.Unlock()
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudS3AccessKey_unknownService names the service in the error.
func TestOfflineDtcloudS3AccessKey_unknownService(t *testing.T) {
	server := httptest.NewServer(newFakeS3())
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      accessKeyConfig(server.URL, 999),
				ExpectError: regexp.MustCompile(`(?s)S3 service 999.*No server found`),
			},
		},
	})
}

// TestOfflineDtcloudS3AccessKey_twoServices: an account with two S3 services
// gets a key on each from one provider block, since a key names its service.
// Buckets on a second service need a second provider block with an alias; the
// in-process test provider is shared by every block, so that part is checked
// with the terraform binary instead.
func TestOfflineDtcloudS3AccessKey_twoServices(t *testing.T) {
	api := newFakeS3()
	api.services[6001] = true
	server := httptest.NewServer(api)
	defer server.Close()

	config := acctest.ProviderConfig(server.URL) + `
resource "dtcloud_s3_access_key" "logs" {
  service_id = 5450
}

resource "dtcloud_s3_access_key" "backups" {
  service_id = 6001
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("dtcloud_s3_access_key.logs", "id", regexp.MustCompile(`^5450:FAKEKEY`)),
					resource.TestMatchResourceAttr("dtcloud_s3_access_key.backups", "id", regexp.MustCompile(`^6001:FAKEKEY`)),
				),
			},
			{Config: config, PlanOnly: true},
		},
	})
}

// TestOfflineDtcloudS3AccessKey_limitReached: a product allows two keys, and
// past that the platform answers a create with an existing key. The second key
// asked for here gets the first one's, which has to be refused, and nothing
// it was handed may be deleted.
func TestOfflineDtcloudS3AccessKey_limitReached(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_access_key" "first" {
  service_id = 5450
}

resource "dtcloud_s3_access_key" "second" {
  service_id = 5450
  depends_on = [dtcloud_s3_access_key.first]
}
`,
				ExpectError: regexp.MustCompile(`(?s)S3 product 5450 has no room for another access key.*allows 2`),
			},
			{
				// The refused create left the key it was handed in place.
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_access_key" "first" {
  service_id = 5450
}
`,
				Check: func(*terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					if _, ok := api.keys["FAKEKEY0001"]; !ok {
						return fmt.Errorf("the refused create deleted the key it was handed")
					}
					return nil
				},
			},
		},
	})
}

// TestOfflineDtcloudS3AccessKey_ownKeyReturned: with the product full and the
// provider's own key the newest, the platform hands that one back. Taking it
// would let a destroy revoke the key Terraform itself signs with.
func TestOfflineDtcloudS3AccessKey_ownKeyReturned(t *testing.T) {
	api := newFakeS3()
	api.keys["console-key"] = "console-secret"
	api.serviceKeys[5450] = []string{"console-key", "test-s3-access-key"}
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_access_key" "app" {
  service_id = 5450
}
`,
				ExpectError: regexp.MustCompile(`has no room for another access key`),
			},
		},
	})
}
