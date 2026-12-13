data "piratetm_s3_storages" "all" {}

resource "piratetm_s3_bucket" "assets" {
  storage_id = data.piratetm_s3_storages.all.storages[0].id
  name       = "example-assets"
}
