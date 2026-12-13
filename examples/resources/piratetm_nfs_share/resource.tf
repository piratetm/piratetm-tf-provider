resource "piratetm_nfs_share" "uploads" {
  server_id = piratetm_nfs_server.files.id
  name      = "uploads"
}

output "mount" {
  value = piratetm_nfs_share.uploads.mount_command
}
