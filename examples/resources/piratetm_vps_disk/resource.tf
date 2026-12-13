resource "piratetm_vps_disk" "data" {
  vps_id  = piratetm_vps.web.id
  size_gb = 100
}
