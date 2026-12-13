resource "piratetm_s3_bucket_key" "app" {
  storage_id = piratetm_s3_bucket.assets.storage_id
  bucket     = piratetm_s3_bucket.assets.name
  permission = "readwrite"
}

output "s3_endpoint" {
  value = piratetm_s3_bucket.assets.endpoint
}
