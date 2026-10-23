# Anyone may read what is under public/ in the assets bucket.
resource "dtcloud_s3_bucket_policy" "assets" {
  bucket = dtcloud_s3_bucket.assets.name
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "PublicRead"
      Effect    = "Allow"
      Principal = "*"
      Action    = ["s3:GetObject"]
      Resource  = ["arn:aws:s3:::${dtcloud_s3_bucket.assets.name}/public/*"]
    }]
  })
}
