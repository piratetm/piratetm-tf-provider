resource "piratetm_nfs_server" "files" {
  name      = "files"
  tariff_id = data.piratetm_tariff.nfs.id
  disk_gb   = 200
}
