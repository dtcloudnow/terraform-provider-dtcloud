# A bucket for log chunks: old chunks expire, and every version is kept for a
# week after it is replaced.
resource "dtcloud_s3_bucket" "logs" {
  name = "example-org-logs"

  versioning {
    enabled = true
  }

  lifecycle_rule {
    id              = "expire-chunks"
    prefix          = "chunks/"
    expiration_days = 30

    noncurrent_version_expiration_days     = 7
    abort_incomplete_multipart_upload_days = 3
  }
}

# A bucket a web page in another site reads from.
resource "dtcloud_s3_bucket" "assets" {
  name = "example-org-assets"

  cors_rule {
    allowed_methods = ["GET", "HEAD"]
    allowed_origins = ["https://www.example.com"]
    max_age_seconds = 3600
  }
}
