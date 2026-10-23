package config

import (
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// S3Settings reach the object storage service. They are optional: only the
// dtcloud_s3_* resources use them, and the client is built on first use, so a
// configuration without S3 never needs them.
type S3Settings struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	// Region only feeds the request signature; the service accepts any.
	Region string
}

// DefaultS3Region signs requests when no region is set.
const DefaultS3Region = "us-east-1"

var errS3NotConfigured = errors.New("the dtcloud_s3_* resources need the object storage endpoint and an S3 access key: " +
	"set endpoint, access_key and secret_key in the provider's s3 block, or DTCLOUD_S3_ENDPOINT, " +
	"DTCLOUD_S3_ACCESS_KEY and DTCLOUD_S3_SECRET_KEY. In the console, the S3 product's Authentication Info " +
	"tab under My Products shows the endpoint and generates the keys")

// S3 returns the object storage client, built the first time it is asked for.
func (c *CombinedConfig) S3() (*s3.Client, error) {
	c.s3Once.Do(func() {
		c.s3Client, c.s3Err = NewS3Client(c.s3Settings)
	})
	return c.s3Client, c.s3Err
}

// ClaimS3Key records an access key handed out in this run, and reports false
// when it was handed out already or is the provider's own: a product whose
// keys are all taken answers a create with an existing key instead of an error.
func (c *CombinedConfig) ClaimS3Key(keyID string) bool {
	c.s3KeysMu.Lock()
	defer c.s3KeysMu.Unlock()
	if keyID == c.s3Settings.AccessKey || c.s3Keys[keyID] {
		return false
	}
	if c.s3Keys == nil {
		c.s3Keys = map[string]bool{}
	}
	c.s3Keys[keyID] = true
	return true
}

// S3Endpoint returns the configured endpoint without a trailing slash.
func (c *CombinedConfig) S3Endpoint() string {
	return strings.TrimRight(c.s3Settings.Endpoint, "/")
}

// NewS3Client builds a client for the given settings; it also checks a key the
// provider created, signed with that key.
func NewS3Client(s S3Settings) (*s3.Client, error) {
	if s.Endpoint == "" || s.AccessKey == "" || s.SecretKey == "" {
		return nil, errS3NotConfigured
	}
	region := s.Region
	if region == "" {
		region = DefaultS3Region
	}
	return s3.NewFromConfig(aws.Config{
		Region:      region,
		Credentials: credentials.NewStaticCredentialsProvider(s.AccessKey, s.SecretKey, ""),
	}, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(strings.TrimRight(s.Endpoint, "/"))
		// The service has no per-bucket host names.
		o.UsePathStyle = true
		// Newer SDKs add checksums to every request by default, which not every
		// S3-compatible service accepts.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	}), nil
}
