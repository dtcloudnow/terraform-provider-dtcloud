package objectstorage

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// maxS3Keys is how many access keys a product allows.
const maxS3Keys = 2

// ResourceDtcloudS3AccessKey creates an access key on an S3 service, through
// the DT Cloud API. The API's key list is not complete, so a key is checked by
// using it: the S3 endpoint refuses one that was deleted.
// The id is `<service_id>:<access_key>`.
func ResourceDtcloudS3AccessKey() *schema.Resource {
	return &schema.Resource{
		Description: "Creates an access key for an object storage (S3) service, for an application to reach its buckets with.",

		CreateContext: resourceDtcloudS3AccessKeyCreate,
		ReadContext:   resourceDtcloudS3AccessKeyRead,
		DeleteContext: resourceDtcloudS3AccessKeyDelete,

		Schema: map[string]*schema.Schema{
			"service_id": {
				Type:         schema.TypeInt,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.IntAtLeast(1),
				Description:  "Product ID of the S3 product the key belongs to, as the My Products list in the console shows it.",
			},
			"access_key": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "The access key id.",
			},
			"secret_key": {
				Type:      schema.TypeString,
				Computed:  true,
				Sensitive: true,
				Description: "The secret key. The service shows it only when the key is created, so it is kept in " +
					"the state: keep the state private.",
			},
			"endpoint": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Address of the service's object storage, for the application using the key.",
			},
		},

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(5 * time.Minute),
			Delete: schema.DefaultTimeout(5 * time.Minute),
		},
	}
}

func resourceDtcloudS3AccessKeyCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	serviceID := d.Get("service_id").(int)

	created, _, err := client.S3Key.Create(ctx, serviceID)
	if err != nil {
		return diag.Errorf("Error creating an access key on S3 service %d: %s", serviceID, err)
	}
	if created.Data.KeyID == "" || created.Data.SecretKey == "" {
		return diag.Errorf("S3 service %d accepted the key but returned none (%s %s)", serviceID, created.Result, created.Message)
	}
	// The key returned is someone else's, so it is left alone.
	if !meta.(*config.CombinedConfig).ClaimS3Key(created.Data.KeyID) {
		return diag.Errorf("S3 product %d has no room for another access key. A product allows %d, and when they "+
			"are taken the platform answers with an existing key instead of refusing. Delete a key on the "+
			"product's Authentication Info tab, or remove a dtcloud_s3_access_key, and apply again.", serviceID, maxS3Keys)
	}
	d.SetId(fmt.Sprintf("%d:%s", serviceID, created.Data.KeyID))
	d.Set("access_key", created.Data.KeyID)
	d.Set("secret_key", created.Data.SecretKey)

	endpoint, gone, diags := serviceEndpoint(ctx, meta, serviceID)
	if diags != nil {
		return diags
	}
	if gone {
		return diag.Errorf("S3 service %d disappeared right after the key was created", serviceID)
	}
	d.Set("endpoint", endpoint)

	// A new key takes a moment to reach the storage; until it does, the read
	// that follows would take it for deleted.
	err = retry.RetryContext(ctx, d.Timeout(schema.TimeoutCreate), func() *retry.RetryError {
		ok, err := keyWorks(ctx, endpoint, created.Data.KeyID, created.Data.SecretKey)
		switch {
		case err != nil:
			return retry.NonRetryableError(err)
		case !ok:
			return retry.RetryableError(fmt.Errorf("the storage does not accept the key yet"))
		}
		return nil
	})
	if err != nil {
		return diag.Errorf("Error waiting for the access key of S3 service %d to work: %s", serviceID, err)
	}
	return resourceDtcloudS3AccessKeyRead(ctx, d, meta)
}

func resourceDtcloudS3AccessKeyRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	serviceID := d.Get("service_id").(int)

	endpoint, gone, diags := serviceEndpoint(ctx, meta, serviceID)
	if diags != nil {
		return diags
	}
	if gone {
		d.SetId("")
		return nil
	}
	d.Set("endpoint", endpoint)

	ok, err := keyWorks(ctx, endpoint, d.Get("access_key").(string), d.Get("secret_key").(string))
	if err != nil {
		return diag.Errorf("Error checking the access key of S3 service %d: %s", serviceID, err)
	}
	if !ok {
		d.SetId("")
	}
	return nil
}

func resourceDtcloudS3AccessKeyDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	serviceID := d.Get("service_id").(int)

	_, err := client.S3Key.Delete(ctx, serviceID, d.Get("access_key").(string))
	if err != nil && !dterr.IsNotFound(err) && !isServiceGone(err) {
		return diag.Errorf("Error deleting the access key of S3 service %d: %s", serviceID, err)
	}
	return nil
}

// isServiceGone reports a service that no longer exists; its keys went with it.
func isServiceGone(err error) bool {
	return err != nil && strings.Contains(err.Error(), "No server found")
}

// serviceEndpoint returns the service's S3 endpoint, or gone when the service
// no longer exists.
func serviceEndpoint(ctx context.Context, meta interface{}, serviceID int) (string, bool, diag.Diagnostics) {
	client := meta.(*config.CombinedConfig).DTClient()
	keys, _, err := client.S3Key.List(ctx, serviceID)
	if err != nil {
		if isServiceGone(err) {
			return "", true, nil
		}
		return "", false, diag.Errorf("Error reading S3 service %d: %s", serviceID, err)
	}
	return strings.TrimRight(keys.Data.Server.Settings.APIEndpoint, "/"), false, nil
}

// keyWorks reports whether the storage accepts the key. A refused key reports
// false; any other failure is an error, so that a network fault is never taken
// for a deleted key.
func keyWorks(ctx context.Context, endpoint, accessKey, secretKey string) (bool, error) {
	s3c, err := config.NewS3Client(config.S3Settings{Endpoint: endpoint, AccessKey: accessKey, SecretKey: secretKey})
	if err != nil {
		return false, err
	}
	if _, err := s3c.ListBuckets(ctx, &s3.ListBucketsInput{}); err != nil {
		if errorCode(err) == "InvalidAccessKeyId" {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
