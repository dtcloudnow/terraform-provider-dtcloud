package sweep

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/objectstorage"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	resource.AddTestSweepers("dtcloud_s3_bucket", &resource.Sweeper{
		Name: "dtcloud_s3_bucket",
		F:    sweepS3Buckets,
	})
}

// Buckets are emptied first: a bucket holding objects is not deleted. Without
// the S3 settings there is nothing this run could have created.
func sweepS3Buckets(region string) error {
	if os.Getenv("DTCLOUD_S3_ENDPOINT") == "" {
		log.Printf("[INFO] skipping object storage: DTCLOUD_S3_ENDPOINT is not set")
		return nil
	}
	if _, err := client(region); err != nil {
		return err
	}
	meta, err := acctest.Meta()
	if err != nil {
		return err
	}
	s3c, err := meta.S3()
	if err != nil {
		return err
	}
	ctx := context.Background()

	out, err := s3c.ListBuckets(ctx, &s3.ListBucketsInput{})
	if err != nil {
		return err
	}
	var names []string
	for _, b := range out.Buckets {
		if name := aws.ToString(b.Name); isTestResource(name) {
			names = append(names, name)
		}
	}
	return deleteAll("buckets", names, names, func(name string) error {
		if err := objectstorage.EmptyBucket(ctx, s3c, name); err != nil {
			return err
		}
		_, err := s3c.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(name)})
		return err
	})
}
