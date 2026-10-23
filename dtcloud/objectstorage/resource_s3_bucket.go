package objectstorage

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// ResourceDtcloudS3Bucket manages a bucket and the settings that live on it:
// versioning, lifecycle rules and CORS. The id is the bucket name.
func ResourceDtcloudS3Bucket() *schema.Resource {
	return &schema.Resource{
		Description: "Manages an object storage (S3) bucket, with its versioning, lifecycle rules and CORS rules.",

		CreateContext: resourceDtcloudS3BucketCreate,
		ReadContext:   resourceDtcloudS3BucketRead,
		UpdateContext: resourceDtcloudS3BucketUpdate,
		DeleteContext: resourceDtcloudS3BucketDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},
		CustomizeDiff: checkLifecycleRules,

		Schema: map[string]*schema.Schema{
			"name": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validateBucketName,
				Description: "Name of the bucket: 3 to 63 lowercase letters, digits, dots and hyphens. Names are shared " +
					"by every account on the service, so one taken by anybody else is refused.",
			},
			"force_destroy": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
				Description: "Delete every object in the bucket, every version included, when the bucket is destroyed. " +
					"Without it a bucket that still holds objects is not deleted. Apply it before the destroy that needs it.",
			},
			"versioning": {
				Type:     schema.TypeList,
				Optional: true,
				Computed: true,
				MaxItems: 1,
				Description: "Keep every version of every object. Once on, versioning cannot be removed from a bucket, " +
					"only suspended: `enabled = false` stops new versions and keeps the old ones. Left out, the " +
					"bucket's setting is reported and not changed.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"enabled": {
							Type:        schema.TypeBool,
							Required:    true,
							Description: "`true` keeps versions; `false` suspends versioning.",
						},
					},
				},
			},
			"lifecycle_rule": {
				Type:     schema.TypeList,
				Optional: true,
				Description: "Rules that delete objects after a number of days. Each rule needs at least one of " +
					"`expiration_days`, `noncurrent_version_expiration_days` and `abort_incomplete_multipart_upload_days`.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id": {
							Type:         schema.TypeString,
							Required:     true,
							ValidateFunc: validation.StringLenBetween(1, 255),
							Description:  "Name of the rule, unique in the bucket.",
						},
						"enabled": {
							Type:        schema.TypeBool,
							Optional:    true,
							Default:     true,
							Description: "Whether the rule is applied.",
						},
						"prefix": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "Apply the rule only to keys starting with this, such as `logs/`. Empty applies it to every object.",
						},
						"expiration_days": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntAtLeast(1),
							Description:  "Delete objects this many days after they were written.",
						},
						"noncurrent_version_expiration_days": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntAtLeast(1),
							Description:  "Delete an old version this many days after a newer one replaced it. Applies to versioned buckets.",
						},
						"abort_incomplete_multipart_upload_days": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntAtLeast(1),
							Description:  "Discard the parts of an upload left unfinished this many days after it started.",
						},
					},
				},
			},
			"cors_rule": {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Cross-origin rules, for browsers that read the bucket from another site.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"allowed_methods": {
							Type:     schema.TypeList,
							Required: true,
							MinItems: 1,
							Elem: &schema.Schema{
								Type:         schema.TypeString,
								ValidateFunc: validation.StringInSlice([]string{"GET", "PUT", "POST", "DELETE", "HEAD"}, false),
							},
							Description: "HTTP methods allowed: `GET`, `PUT`, `POST`, `DELETE`, `HEAD`.",
						},
						"allowed_origins": {
							Type:        schema.TypeList,
							Required:    true,
							MinItems:    1,
							Elem:        &schema.Schema{Type: schema.TypeString},
							Description: "Origins allowed, such as `https://example.com`, or `*` for any.",
						},
						"allowed_headers": {
							Type:        schema.TypeList,
							Optional:    true,
							Elem:        &schema.Schema{Type: schema.TypeString},
							Description: "Request headers a browser may send.",
						},
						"expose_headers": {
							Type:        schema.TypeList,
							Optional:    true,
							Elem:        &schema.Schema{Type: schema.TypeString},
							Description: "Response headers a browser may read.",
						},
						"max_age_seconds": {
							Type:         schema.TypeInt,
							Optional:     true,
							ValidateFunc: validation.IntAtLeast(0),
							Description:  "How long a browser may cache the answer to a preflight request.",
						},
					},
				},
			},
			"url": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Address of the bucket: the endpoint followed by the bucket name.",
			},
		},

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(5 * time.Minute),
			Update: schema.DefaultTimeout(5 * time.Minute),
			// Emptying a large bucket deletes object by object.
			Delete: schema.DefaultTimeout(60 * time.Minute),
		},
	}
}

// checkLifecycleRules refuses at plan time a rule that would do nothing, which
// the service would only refuse at apply.
func checkLifecycleRules(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	for i, raw := range d.Get("lifecycle_rule").([]interface{}) {
		r, _ := raw.(map[string]interface{})
		if r == nil {
			continue
		}
		if r["expiration_days"].(int) == 0 && r["noncurrent_version_expiration_days"].(int) == 0 &&
			r["abort_incomplete_multipart_upload_days"].(int) == 0 {
			return fmt.Errorf("lifecycle_rule %d (%q) has nothing to do: set expiration_days, "+
				"noncurrent_version_expiration_days or abort_incomplete_multipart_upload_days", i, r["id"])
		}
	}
	return nil
}

func resourceDtcloudS3BucketCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client, diags := s3Client(meta)
	if diags != nil {
		return diags
	}
	name := d.Get("name").(string)

	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(name)}); err != nil {
		switch errorCode(err) {
		case "BucketAlreadyExists":
			return diag.Errorf("Bucket name %q is taken: bucket names are shared by every account on the service. Pick another.", name)
		case "BucketAlreadyOwnedByYou":
			return diag.Errorf("Bucket %q already exists in this account. Bring it under Terraform with "+
				"`terraform import`, giving the bucket name as the id.", name)
		}
		return diag.Errorf("Error creating bucket %q: %s", name, err)
	}
	d.SetId(name)

	if diags := applyBucketSettings(ctx, client, d, true); diags != nil {
		return diags
	}
	return resourceDtcloudS3BucketRead(ctx, d, meta)
}

func resourceDtcloudS3BucketUpdate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client, diags := s3Client(meta)
	if diags != nil {
		return diags
	}
	if diags := applyBucketSettings(ctx, client, d, false); diags != nil {
		return diags
	}
	return resourceDtcloudS3BucketRead(ctx, d, meta)
}

// applyBucketSettings writes the settings that changed, or on create the ones
// configured.
func applyBucketSettings(ctx context.Context, client *s3.Client, d *schema.ResourceData, creating bool) diag.Diagnostics {
	bucket := aws.String(d.Id())

	if v, ok := d.GetOk("versioning"); ok && (creating || d.HasChange("versioning")) {
		status := types.BucketVersioningStatusSuspended
		if block, _ := v.([]interface{})[0].(map[string]interface{}); block != nil && block["enabled"].(bool) {
			status = types.BucketVersioningStatusEnabled
		}
		if creating && status == types.BucketVersioningStatusSuspended {
			// A new bucket is unversioned already; suspending it would only
			// leave it reported as suspended.
		} else if _, err := client.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{
			Bucket:                  bucket,
			VersioningConfiguration: &types.VersioningConfiguration{Status: status},
		}); err != nil {
			return diag.Errorf("Error setting versioning on bucket %q: %s", d.Id(), err)
		}
	}

	if creating || d.HasChange("lifecycle_rule") {
		rules := expandLifecycleRules(d.Get("lifecycle_rule").([]interface{}))
		var err error
		switch {
		case len(rules) > 0:
			_, err = client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
				Bucket:                 bucket,
				LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: rules},
			})
		case !creating:
			_, err = client.DeleteBucketLifecycle(ctx, &s3.DeleteBucketLifecycleInput{Bucket: bucket})
		}
		if err != nil {
			return diag.Errorf("Error setting the lifecycle rules of bucket %q: %s", d.Id(), err)
		}
	}

	if creating || d.HasChange("cors_rule") {
		rules := expandCORSRules(d.Get("cors_rule").([]interface{}))
		var err error
		switch {
		case len(rules) > 0:
			_, err = client.PutBucketCors(ctx, &s3.PutBucketCorsInput{
				Bucket:            bucket,
				CORSConfiguration: &types.CORSConfiguration{CORSRules: rules},
			})
		case !creating:
			_, err = client.DeleteBucketCors(ctx, &s3.DeleteBucketCorsInput{Bucket: bucket})
		}
		if err != nil {
			return diag.Errorf("Error setting the CORS rules of bucket %q: %s", d.Id(), err)
		}
	}
	return nil
}

func resourceDtcloudS3BucketRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client, diags := s3Client(meta)
	if diags != nil {
		return diags
	}
	bucket := aws.String(d.Id())

	if _, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: bucket}); err != nil {
		if isNotFound(err) {
			d.SetId("")
			return nil
		}
		return diag.Errorf("Error reading bucket %q: %s", d.Id(), err)
	}

	versioning, err := client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: bucket})
	if err != nil {
		return diag.Errorf("Error reading the versioning of bucket %q: %s", d.Id(), err)
	}
	var lifecycle []types.LifecycleRule
	if out, err := client.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: bucket}); err == nil {
		lifecycle = out.Rules
	} else if !isUnset(err, "NoSuchLifecycleConfiguration") {
		return diag.Errorf("Error reading the lifecycle rules of bucket %q: %s", d.Id(), err)
	}
	var cors []types.CORSRule
	if out, err := client.GetBucketCors(ctx, &s3.GetBucketCorsInput{Bucket: bucket}); err == nil {
		cors = out.CORSRules
	} else if !isUnset(err, "NoSuchCORSConfiguration") {
		return diag.Errorf("Error reading the CORS rules of bucket %q: %s", d.Id(), err)
	}

	d.Set("name", d.Id())
	d.Set("url", meta.(*config.CombinedConfig).S3Endpoint()+"/"+d.Id())
	d.Set("versioning", flattenVersioning(versioning.Status))
	d.Set("lifecycle_rule", flattenLifecycleRules(lifecycle))
	d.Set("cors_rule", flattenCORSRules(cors))
	return nil
}

func resourceDtcloudS3BucketDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client, diags := s3Client(meta)
	if diags != nil {
		return diags
	}

	if d.Get("force_destroy").(bool) {
		if err := EmptyBucket(ctx, client, d.Id()); err != nil {
			if isNotFound(err) {
				return nil
			}
			return diag.Errorf("Error emptying bucket %q: %s", d.Id(), err)
		}
	}
	if _, err := client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(d.Id())}); err != nil {
		switch {
		case isNotFound(err):
			return nil
		case errorCode(err) == "BucketNotEmpty":
			return diag.Errorf("Bucket %q still holds objects, so it was not deleted. Empty it, or set "+
				"force_destroy = true and apply before destroying it.", d.Id())
		}
		return diag.Errorf("Error deleting bucket %q: %s", d.Id(), err)
	}
	return nil
}

// flattenVersioning reports a bucket that was never versioned as no block.
func flattenVersioning(status types.BucketVersioningStatus) []interface{} {
	switch status {
	case types.BucketVersioningStatusEnabled:
		return []interface{}{map[string]interface{}{"enabled": true}}
	case types.BucketVersioningStatusSuspended:
		return []interface{}{map[string]interface{}{"enabled": false}}
	}
	return []interface{}{}
}

func expandLifecycleRules(raw []interface{}) []types.LifecycleRule {
	rules := make([]types.LifecycleRule, 0, len(raw))
	for _, item := range raw {
		r, _ := item.(map[string]interface{})
		if r == nil {
			continue
		}
		rule := types.LifecycleRule{
			ID:     aws.String(r["id"].(string)),
			Status: types.ExpirationStatusDisabled,
			Filter: &types.LifecycleRuleFilter{Prefix: aws.String(r["prefix"].(string))},
		}
		if r["enabled"].(bool) {
			rule.Status = types.ExpirationStatusEnabled
		}
		if days := r["expiration_days"].(int); days > 0 {
			rule.Expiration = &types.LifecycleExpiration{Days: aws.Int32(int32(days))}
		}
		if days := r["noncurrent_version_expiration_days"].(int); days > 0 {
			rule.NoncurrentVersionExpiration = &types.NoncurrentVersionExpiration{NoncurrentDays: aws.Int32(int32(days))}
		}
		if days := r["abort_incomplete_multipart_upload_days"].(int); days > 0 {
			rule.AbortIncompleteMultipartUpload = &types.AbortIncompleteMultipartUpload{DaysAfterInitiation: aws.Int32(int32(days))}
		}
		rules = append(rules, rule)
	}
	return rules
}

func flattenLifecycleRules(rules []types.LifecycleRule) []interface{} {
	out := make([]interface{}, 0, len(rules))
	for _, rule := range rules {
		// The prefix arrives in the filter, or at the top level from services
		// that still speak the older form.
		prefix := aws.ToString(rule.Prefix)
		if rule.Filter != nil && rule.Filter.Prefix != nil {
			prefix = aws.ToString(rule.Filter.Prefix)
		}
		r := map[string]interface{}{
			"id":                                     aws.ToString(rule.ID),
			"enabled":                                rule.Status == types.ExpirationStatusEnabled,
			"prefix":                                 prefix,
			"expiration_days":                        0,
			"noncurrent_version_expiration_days":     0,
			"abort_incomplete_multipart_upload_days": 0,
		}
		if rule.Expiration != nil {
			r["expiration_days"] = int(aws.ToInt32(rule.Expiration.Days))
		}
		if rule.NoncurrentVersionExpiration != nil {
			r["noncurrent_version_expiration_days"] = int(aws.ToInt32(rule.NoncurrentVersionExpiration.NoncurrentDays))
		}
		if rule.AbortIncompleteMultipartUpload != nil {
			r["abort_incomplete_multipart_upload_days"] = int(aws.ToInt32(rule.AbortIncompleteMultipartUpload.DaysAfterInitiation))
		}
		out = append(out, r)
	}
	return out
}

func expandCORSRules(raw []interface{}) []types.CORSRule {
	rules := make([]types.CORSRule, 0, len(raw))
	for _, item := range raw {
		r, _ := item.(map[string]interface{})
		if r == nil {
			continue
		}
		rule := types.CORSRule{
			AllowedMethods: expandStrings(r["allowed_methods"]),
			AllowedOrigins: expandStrings(r["allowed_origins"]),
			AllowedHeaders: expandStrings(r["allowed_headers"]),
			ExposeHeaders:  expandStrings(r["expose_headers"]),
		}
		if age := r["max_age_seconds"].(int); age > 0 {
			rule.MaxAgeSeconds = aws.Int32(int32(age))
		}
		rules = append(rules, rule)
	}
	return rules
}

func flattenCORSRules(rules []types.CORSRule) []interface{} {
	out := make([]interface{}, 0, len(rules))
	for _, rule := range rules {
		out = append(out, map[string]interface{}{
			"allowed_methods": rule.AllowedMethods,
			"allowed_origins": rule.AllowedOrigins,
			"allowed_headers": rule.AllowedHeaders,
			"expose_headers":  rule.ExposeHeaders,
			"max_age_seconds": int(aws.ToInt32(rule.MaxAgeSeconds)),
		})
	}
	return out
}

func expandStrings(v interface{}) []string {
	raw, _ := v.([]interface{})
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if str, ok := s.(string); ok {
			out = append(out, str)
		}
	}
	return out
}
