package objectstorage

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/structure"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// ResourceDtcloudS3BucketPolicy manages a bucket's policy, kept apart from the
// bucket because a policy usually names other resources. The id is the bucket
// name: a bucket has one policy.
func ResourceDtcloudS3BucketPolicy() *schema.Resource {
	return &schema.Resource{
		Description: "Manages the access policy of an object storage (S3) bucket.",

		CreateContext: resourceDtcloudS3BucketPolicyPut,
		ReadContext:   resourceDtcloudS3BucketPolicyRead,
		UpdateContext: resourceDtcloudS3BucketPolicyPut,
		DeleteContext: resourceDtcloudS3BucketPolicyDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"bucket": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validateBucketName,
				Description:  "Name of the bucket the policy applies to.",
			},
			"policy": {
				Type:             schema.TypeString,
				Required:         true,
				ValidateFunc:     validation.StringIsJSON,
				DiffSuppressFunc: structure.SuppressJsonDiff,
				Description: "The policy document, in the S3 bucket policy language. Write it with `jsonencode()`; " +
					"differences of layout alone are not changes.",
			},
		},

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(5 * time.Minute),
			Update: schema.DefaultTimeout(5 * time.Minute),
			Delete: schema.DefaultTimeout(5 * time.Minute),
		},
	}
}

func resourceDtcloudS3BucketPolicyPut(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client, diags := s3Client(meta)
	if diags != nil {
		return diags
	}
	bucket := d.Get("bucket").(string)

	if _, err := client.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{
		Bucket: aws.String(bucket),
		Policy: aws.String(d.Get("policy").(string)),
	}); err != nil {
		if isNotFound(err) {
			return diag.Errorf("Bucket %q does not exist, so its policy cannot be set", bucket)
		}
		return diag.Errorf("Error setting the policy of bucket %q: %s", bucket, err)
	}
	d.SetId(bucket)
	return resourceDtcloudS3BucketPolicyRead(ctx, d, meta)
}

func resourceDtcloudS3BucketPolicyRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client, diags := s3Client(meta)
	if diags != nil {
		return diags
	}

	out, err := client.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: aws.String(d.Id())})
	if err != nil {
		if isUnset(err, "NoSuchBucketPolicy") || errorCode(err) == "NoSuchBucket" {
			d.SetId("")
			return nil
		}
		return diag.Errorf("Error reading the policy of bucket %q: %s", d.Id(), err)
	}

	d.Set("bucket", d.Id())
	d.Set("policy", aws.ToString(out.Policy))
	return nil
}

func resourceDtcloudS3BucketPolicyDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client, diags := s3Client(meta)
	if diags != nil {
		return diags
	}

	if _, err := client.DeleteBucketPolicy(ctx, &s3.DeleteBucketPolicyInput{Bucket: aws.String(d.Id())}); err != nil {
		if isUnset(err, "NoSuchBucketPolicy") || errorCode(err) == "NoSuchBucket" {
			return nil
		}
		return diag.Errorf("Error deleting the policy of bucket %q: %s", d.Id(), err)
	}
	return nil
}
