package objectstorage_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func policyConfig(endpoint, action string) string {
	return s3ProviderConfig(endpoint) + fmt.Sprintf(`
resource "dtcloud_s3_bucket" "test" {
  name = "public-bucket"
}

resource "dtcloud_s3_bucket_policy" "test" {
  bucket = dtcloud_s3_bucket.test.name
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "PublicRead"
      Effect    = "Allow"
      Principal = "*"
      Action    = [%q]
      Resource  = ["arn:aws:s3:::public-bucket/public/*"]
    }]
  })
}
`, action)
}

// TestOfflineDtcloudS3BucketPolicy_basic: the policy is set, changed in place,
// imported by bucket name and removed with the resource.
func TestOfflineDtcloudS3BucketPolicy_basic(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	actions := func() ([]string, error) {
		b, ok := api.bucket("public-bucket")
		if !ok || b.policy == nil {
			return nil, fmt.Errorf("no policy on the bucket")
		}
		var doc struct {
			Statement []struct {
				Action []string
			}
		}
		if err := json.Unmarshal(b.policy, &doc); err != nil {
			return nil, err
		}
		return doc.Statement[0].Action, nil
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: policyConfig(server.URL, "s3:GetObject"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_s3_bucket_policy.test", "id", "public-bucket"),
					func(*terraform.State) error {
						got, err := actions()
						if err != nil || len(got) != 1 || got[0] != "s3:GetObject" {
							return fmt.Errorf("policy actions on the service = %v (%v)", got, err)
						}
						return nil
					},
				),
			},
			{Config: policyConfig(server.URL, "s3:GetObject"), PlanOnly: true},
			{
				Config: policyConfig(server.URL, "s3:ListBucket"),
				Check: func(*terraform.State) error {
					got, err := actions()
					if err != nil || got[0] != "s3:ListBucket" {
						return fmt.Errorf("policy actions on the service = %v (%v)", got, err)
					}
					return nil
				},
			},
			{
				ResourceName:      "dtcloud_s3_bucket_policy.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// Removing only the policy resource deletes the policy and keeps
				// the bucket.
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "public-bucket"
}
`,
				Check: func(*terraform.State) error {
					b, ok := api.bucket("public-bucket")
					if !ok {
						return fmt.Errorf("the bucket went with its policy")
					}
					if b.policy != nil {
						return fmt.Errorf("the policy was left on the bucket")
					}
					return nil
				},
			},
		},
	})
}

// TestOfflineDtcloudS3BucketPolicy_layoutIsNoChange: the service returns the
// document as stored; a policy that differs only in layout plans nothing.
func TestOfflineDtcloudS3BucketPolicy_layoutIsNoChange(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	config := policyConfig(server.URL, "s3:GetObject")
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					b, _ := api.bucket("public-bucket")
					var doc interface{}
					api.mu.Lock()
					defer api.mu.Unlock()
					json.Unmarshal(b.policy, &doc)
					b.policy, _ = json.MarshalIndent(doc, "", "    ")
				},
				Config:   config,
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudS3BucketPolicy_removedOutside: a policy deleted outside
// Terraform is planned again.
func TestOfflineDtcloudS3BucketPolicy_removedOutside(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	config := policyConfig(server.URL, "s3:GetObject")
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					b, _ := api.bucket("public-bucket")
					api.mu.Lock()
					b.policy = nil
					api.mu.Unlock()
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudS3BucketPolicy_invalidJSON is refused at plan.
func TestOfflineDtcloudS3BucketPolicy_invalidJSON(t *testing.T) {
	server := httptest.NewServer(newFakeS3())
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket_policy" "test" {
  bucket = "some-bucket"
  policy = "{not json"
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`policy.*JSON|JSON.*policy|invalid character`),
			},
		},
	})
}
