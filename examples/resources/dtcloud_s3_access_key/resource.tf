# A key for the log collector, revoked when the resource is removed. 5450 is the
# S3 product's Product ID under My Products.
resource "dtcloud_s3_access_key" "loki" {
  service_id = 5450
}

# Hand the key to the application, for example as a Kubernetes secret.
output "loki_storage" {
  value = {
    endpoint   = dtcloud_s3_access_key.loki.endpoint
    access_key = dtcloud_s3_access_key.loki.access_key
    secret_key = dtcloud_s3_access_key.loki.secret_key
  }
  sensitive = true
}
