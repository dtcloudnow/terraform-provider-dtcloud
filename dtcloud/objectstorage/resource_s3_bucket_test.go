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

// TestOfflineDtcloudS3Bucket_lifecycle: a bucket with every setting, each one
// changed or removed in place, then imported.
func TestOfflineDtcloudS3Bucket_lifecycle(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	full := s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "logs-bucket"

  versioning {
    enabled = true
  }

  lifecycle_rule {
    id              = "expire-logs"
    prefix          = "logs/"
    expiration_days = 30

    noncurrent_version_expiration_days     = 7
    abort_incomplete_multipart_upload_days = 3
  }

  cors_rule {
    allowed_methods = ["GET", "HEAD"]
    allowed_origins = ["https://example.com"]
    max_age_seconds = 600
  }
}
`
	changed := s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "logs-bucket"

  versioning {
    enabled = false
  }

  lifecycle_rule {
    id              = "expire-logs"
    enabled         = false
    expiration_days = 90
  }
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := api.bucket("logs-bucket"); ok {
				return fmt.Errorf("bucket still exists after destroy")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: full,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "id", "logs-bucket"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "url", server.URL+"/logs-bucket"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "versioning.0.enabled", "true"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.prefix", "logs/"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.enabled", "true"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.expiration_days", "30"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.noncurrent_version_expiration_days", "7"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.abort_incomplete_multipart_upload_days", "3"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "cors_rule.0.allowed_methods.#", "2"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "cors_rule.0.max_age_seconds", "600"),
					func(*terraform.State) error {
						b, _ := api.bucket("logs-bucket")
						if b.versioning != "Enabled" {
							return fmt.Errorf("versioning on the service is %q, want Enabled", b.versioning)
						}
						return nil
					},
				),
			},
			{Config: full, PlanOnly: true},
			{
				// Versioning can only be suspended, and removing every CORS rule
				// deletes the configuration rather than leaving an empty one.
				Config: changed,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "versioning.0.enabled", "false"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.enabled", "false"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.prefix", ""),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "lifecycle_rule.0.expiration_days", "90"),
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "cors_rule.#", "0"),
					func(*terraform.State) error {
						b, _ := api.bucket("logs-bucket")
						if b.versioning != "Suspended" {
							return fmt.Errorf("versioning on the service is %q, want Suspended", b.versioning)
						}
						if b.cors != nil {
							return fmt.Errorf("the CORS configuration was left behind")
						}
						return nil
					},
				),
			},
			{Config: changed, PlanOnly: true},
			{
				ResourceName:            "dtcloud_s3_bucket.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_destroy"},
			},
		},
	})
}

// TestOfflineDtcloudS3Bucket_versioningLeftOut: without a versioning block the
// bucket's own setting is reported and nothing plans to change it.
func TestOfflineDtcloudS3Bucket_versioningLeftOut(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	config := s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "plain-bucket"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_s3_bucket.test", "versioning.#", "0"),
					func(*terraform.State) error {
						if b, _ := api.bucket("plain-bucket"); b.versioning != "" || b.lifecycle != nil || b.cors != nil {
							return fmt.Errorf("a bucket with no settings was given some")
						}
						return nil
					},
				),
			},
			{
				PreConfig: func() {
					b, _ := api.bucket("plain-bucket")
					api.mu.Lock()
					b.versioning = "Enabled"
					api.mu.Unlock()
				},
				Config:   config,
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudS3Bucket_nameTaken: names are shared by every account, so
// one taken elsewhere is refused with a message that says so.
func TestOfflineDtcloudS3Bucket_nameTaken(t *testing.T) {
	api := newFakeS3()
	api.taken["backup"] = true
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "backup"
}
`,
				ExpectError: regexp.MustCompile(`(?s)Bucket name "backup" is taken.*shared by every account`),
			},
		},
	})
}

// TestOfflineDtcloudS3Bucket_invalidInput: mistakes the service would refuse
// at apply are caught at plan.
func TestOfflineDtcloudS3Bucket_invalidInput(t *testing.T) {
	server := httptest.NewServer(newFakeS3())
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "Bad_Name"
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`not a valid bucket name`),
			},
			{
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "rules-bucket"

  lifecycle_rule {
    id     = "nothing"
    prefix = "tmp/"
  }
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)lifecycle_rule 0 \("nothing"\) has nothing to do`),
			},
		},
	})
}

// TestOfflineDtcloudS3Bucket_notConfigured: S3 is optional, so a configuration
// that uses it without the settings is told what to set, and only then.
func TestOfflineDtcloudS3Bucket_notConfigured(t *testing.T) {
	server := httptest.NewServer(newFakeS3())
	defer server.Close()
	for _, env := range []string{"DTCLOUD_S3_ENDPOINT", "DTCLOUD_S3_ACCESS_KEY", "DTCLOUD_S3_SECRET_KEY"} {
		t.Setenv(env, "")
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "unconfigured-bucket"
}
`,
				ExpectError: regexp.MustCompile(`(?s)need the object storage endpoint.*DTCLOUD_S3_ENDPOINT`),
			},
		},
	})
}

// TestOfflineDtcloudS3Bucket_forceDestroy: a bucket that still holds objects is
// kept, and force_destroy empties it of every version and delete marker first.
func TestOfflineDtcloudS3Bucket_forceDestroy(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	config := func(force bool) string {
		return s3ProviderConfig(server.URL) + fmt.Sprintf(`
resource "dtcloud_s3_bucket" "test" {
  name          = "full-bucket"
  force_destroy = %t

  versioning {
    enabled = true
  }
}
`, force)
	}
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			if _, ok := api.bucket("full-bucket"); ok {
				return fmt.Errorf("bucket still exists after destroy")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config(false),
				Check: func(*terraform.State) error {
					api.seed("full-bucket", "a.txt", 3)
					api.seed("full-bucket", "b/c.txt", 1)
					return nil
				},
			},
			{
				Config:      config(false),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)still holds objects.*force_destroy = true`),
			},
			{
				Config: config(true),
				Check: func(*terraform.State) error {
					// A delete without a version adds a marker; the empty
					// bucket must cope with those too.
					b, _ := api.bucket("full-bucket")
					api.mu.Lock()
					b.objects["gone.txt"] = []string{"marker99"}
					api.mu.Unlock()
					return nil
				},
			},
		},
	})
}

// TestOfflineDtcloudS3Bucket_disappears: a bucket deleted outside Terraform is
// planned again rather than failing the refresh.
func TestOfflineDtcloudS3Bucket_disappears(t *testing.T) {
	api := newFakeS3()
	server := httptest.NewServer(api)
	defer server.Close()

	config := s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "vanishing-bucket"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					api.mu.Lock()
					delete(api.buckets, "vanishing-bucket")
					api.mu.Unlock()
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudS3Bucket_notProjectScoped: buckets belong to the S3
// service, so they carry no project.
func TestOfflineDtcloudS3Bucket_notProjectScoped(t *testing.T) {
	server := httptest.NewServer(newFakeS3())
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: s3ProviderConfig(server.URL) + `
resource "dtcloud_s3_bucket" "test" {
  name = "unscoped-bucket"
}
`,
				Check: func(s *terraform.State) error {
					attrs := s.RootModule().Resources["dtcloud_s3_bucket.test"].Primary.Attributes
					for k := range attrs {
						if strings.HasPrefix(k, "project_id") {
							return fmt.Errorf("bucket records a project: %s", k)
						}
					}
					return nil
				},
			},
		},
	})
}
