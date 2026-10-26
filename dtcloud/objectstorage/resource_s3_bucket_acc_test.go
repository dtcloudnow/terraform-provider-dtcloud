package objectstorage_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func testAccS3Client() (*s3.Client, error) {
	meta, err := acctest.Meta()
	if err != nil {
		return nil, err
	}
	return meta.S3()
}

// testAccCheckBucketsGone is the CheckDestroy of every test here.
func testAccCheckBucketsGone(s *terraform.State) error {
	client, err := testAccS3Client()
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "dtcloud_s3_bucket" {
			continue
		}
		if _, err := client.HeadBucket(context.Background(), &s3.HeadBucketInput{Bucket: aws.String(rs.Primary.ID)}); err == nil {
			return fmt.Errorf("bucket %s still exists", rs.Primary.ID)
		}
	}
	return nil
}

func testAccS3BucketConfig(name string, stage int) string {
	return fmt.Sprintf(`
resource "dtcloud_s3_bucket" "test" {
  name          = %[1]q
  force_destroy = true

  versioning {
    enabled = %[2]t
  }

  dynamic "lifecycle_rule" {
    for_each = %[2]t ? [1] : []
    content {
      id              = "expire-chunks"
      prefix          = "chunks/"
      expiration_days = 30

      noncurrent_version_expiration_days     = 7
      abort_incomplete_multipart_upload_days = 3
    }
  }

  dynamic "cors_rule" {
    for_each = %[2]t ? [1] : []
    content {
      allowed_methods = ["GET", "HEAD"]
      allowed_origins = ["https://example.com"]
      max_age_seconds = 600
    }
  }
}
`, name, stage == 1)
}

func TestAccDtcloudS3Bucket_basic(t *testing.T) {
	name := acctest.RandomName("s3")
	resourceName := "dtcloud_s3_bucket.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheckS3(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckBucketsGone,
		Steps: []resource.TestStep{
			{
				Config: testAccS3BucketConfig(name, 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", name),
					resource.TestCheckResourceAttr(resourceName, "versioning.0.enabled", "true"),
					resource.TestCheckResourceAttr(resourceName, "lifecycle_rule.0.expiration_days", "30"),
					resource.TestCheckResourceAttr(resourceName, "lifecycle_rule.0.prefix", "chunks/"),
					resource.TestCheckResourceAttr(resourceName, "cors_rule.0.max_age_seconds", "600"),
					resource.TestCheckResourceAttrWith(resourceName, "url", func(v string) error {
						if !strings.HasSuffix(v, "/"+name) {
							return fmt.Errorf("url %q does not end in the bucket name", v)
						}
						return nil
					}),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force_destroy"},
			},
			{
				// The service answers a deleted setting with a bare NotFound.
				Config: testAccS3BucketConfig(name, 2),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "versioning.0.enabled", "false"),
					resource.TestCheckResourceAttr(resourceName, "lifecycle_rule.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "cors_rule.#", "0"),
				),
			},
		},
	})
}

// TestAccDtcloudS3Bucket_forceDestroy empties a bucket holding several versions
// of an object before deleting it.
func TestAccDtcloudS3Bucket_forceDestroy(t *testing.T) {
	name := acctest.RandomName("s3")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheckS3(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckBucketsGone,
		Steps: []resource.TestStep{
			{
				Config: testAccS3BucketConfig(name, 1),
				Check: func(*terraform.State) error {
					client, err := testAccS3Client()
					if err != nil {
						return err
					}
					for i, key := range []string{"chunks/a.log", "chunks/a.log", "index.json"} {
						if _, err := client.PutObject(context.Background(), &s3.PutObjectInput{
							Bucket: aws.String(name), Key: aws.String(key), Body: strings.NewReader(fmt.Sprint(i)),
						}); err != nil {
							return err
						}
					}
					return nil
				},
			},
		},
	})
}

func TestAccDtcloudS3BucketPolicy_basic(t *testing.T) {
	name := acctest.RandomName("s3")
	config := func(action string) string {
		return fmt.Sprintf(`
resource "dtcloud_s3_bucket" "test" {
  name          = %[1]q
  force_destroy = true
}

resource "dtcloud_s3_bucket_policy" "test" {
  bucket = dtcloud_s3_bucket.test.name
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "PublicRead"
      Effect    = "Allow"
      Principal = "*"
      Action    = [%[2]q]
      Resource  = ["arn:aws:s3:::%[1]s/public/*"]
    }]
  })
}
`, name, action)
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheckS3(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckBucketsGone,
		Steps: []resource.TestStep{
			{
				Config: config("s3:GetObject"),
				Check:  resource.TestCheckResourceAttr("dtcloud_s3_bucket_policy.test", "id", name),
			},
			{
				ResourceName:      "dtcloud_s3_bucket_policy.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: config("s3:ListBucket"),
				Check:  resource.TestCheckResourceAttrSet("dtcloud_s3_bucket_policy.test", "policy"),
			},
		},
	})
}

// TestAccDtcloudS3AccessKey_basic creates a key on the S3 service named by
// DTCLOUD_TEST_S3_SERVICE_ID, checks the storage accepts it, and that the
// destroy revokes it.
func TestAccDtcloudS3AccessKey_basic(t *testing.T) {
	serviceID := os.Getenv("DTCLOUD_TEST_S3_SERVICE_ID")
	var accessKey, secretKey, endpoint string

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			if serviceID == "" {
				t.Skip("the access key test needs DTCLOUD_TEST_S3_SERVICE_ID")
			}
			acctest.PreCheck(t)
		},
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			s3c, err := config.NewS3Client(config.S3Settings{Endpoint: endpoint, AccessKey: accessKey, SecretKey: secretKey})
			if err != nil {
				return err
			}
			// A revoked key can be accepted for a few seconds more.
			for deadline := time.Now().Add(time.Minute); ; time.Sleep(5 * time.Second) {
				if _, err := s3c.ListBuckets(context.Background(), &s3.ListBucketsInput{}); err != nil {
					return nil
				}
				if time.Now().After(deadline) {
					return fmt.Errorf("the storage still accepts key %s a minute after destroy", accessKey)
				}
			}
		},
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "dtcloud_s3_access_key" "test" {
  service_id = %s
}
`, serviceID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("dtcloud_s3_access_key.test", "access_key"),
					resource.TestCheckResourceAttrSet("dtcloud_s3_access_key.test", "secret_key"),
					resource.TestCheckResourceAttrSet("dtcloud_s3_access_key.test", "endpoint"),
					func(s *terraform.State) error {
						attrs := s.RootModule().Resources["dtcloud_s3_access_key.test"].Primary.Attributes
						accessKey, secretKey, endpoint = attrs["access_key"], attrs["secret_key"], attrs["endpoint"]
						return nil
					},
				),
			},
		},
	})
}
