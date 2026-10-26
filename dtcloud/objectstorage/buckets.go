// Package objectstorage manages the S3 object storage service. Buckets and
// their policies are reached over S3 at the service's own endpoint, with the
// AWS SDK and an S3 key; access keys through the DT Cloud API. All of it
// belongs to the service, not to a project, so none of it is project scoped.
package objectstorage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
)

// bucketNamePattern is the S3 naming rule: 3 to 63 lowercase letters, digits,
// dots and hyphens, starting and ending with a letter or digit.
var bucketNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func validateBucketName(v interface{}, k string) (warnings []string, errs []error) {
	name := v.(string)
	if !bucketNamePattern.MatchString(name) {
		errs = append(errs, fmt.Errorf("%s %q is not a valid bucket name: 3 to 63 lowercase letters, digits, "+
			"dots and hyphens, starting and ending with a letter or digit", k, name))
	}
	if strings.Contains(name, "..") {
		errs = append(errs, fmt.Errorf("%s %q may not contain two dots in a row", k, name))
	}
	return warnings, errs
}

// s3Client returns the client, or the error explaining how to configure it.
func s3Client(meta interface{}) (*s3.Client, diag.Diagnostics) {
	client, err := meta.(*config.CombinedConfig).S3()
	if err != nil {
		return nil, diag.FromErr(err)
	}
	return client, nil
}

// errorCode returns the S3 error code of err, or "" when it carries none.
func errorCode(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode()
	}
	return ""
}

// isNotFound reports a missing bucket. HeadBucket has no body to carry a code,
// so its 404 arrives as NotFound.
func isNotFound(err error) bool {
	switch errorCode(err) {
	case "NoSuchBucket", "NotFound":
		return true
	}
	return false
}

// isUnset reports a bucket setting that is not there: the S3 code for it, or
// the bare NotFound the service answers instead once a setting was deleted.
// Only meaningful once the bucket itself is known to exist.
func isUnset(err error, code string) bool {
	switch errorCode(err) {
	case code, "NotFound":
		return true
	}
	return false
}

// EmptyBucket deletes every object version and delete marker in the bucket; the
// sweepers use it too. Objects go one by one: the batch delete needs a checksum
// header that not every S3-compatible service accepts.
func EmptyBucket(ctx context.Context, client *s3.Client, bucket string) error {
	in := &s3.ListObjectVersionsInput{Bucket: aws.String(bucket)}
	for {
		out, err := client.ListObjectVersions(ctx, in)
		if err != nil {
			return fmt.Errorf("listing the objects: %w", err)
		}
		for _, v := range out.Versions {
			if err := deleteVersion(ctx, client, bucket, v.Key, v.VersionId); err != nil {
				return err
			}
		}
		for _, m := range out.DeleteMarkers {
			if err := deleteVersion(ctx, client, bucket, m.Key, m.VersionId); err != nil {
				return err
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			return nil
		}
		in.KeyMarker, in.VersionIdMarker = out.NextKeyMarker, out.NextVersionIdMarker
	}
}

func deleteVersion(ctx context.Context, client *s3.Client, bucket string, key, version *string) error {
	in := &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: key}
	// Without a version a versioned bucket only gains a delete marker. An object
	// stored before versioning was turned on lists as "null", which S3 accepts.
	if aws.ToString(version) != "" {
		in.VersionId = version
	}
	if _, err := client.DeleteObject(ctx, in); err != nil && errorCode(err) != "NoSuchKey" {
		return fmt.Errorf("deleting %s: %w", aws.ToString(key), err)
	}
	return nil
}
