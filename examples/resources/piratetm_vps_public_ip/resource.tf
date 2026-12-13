resource "piratetm_vps_public_ip" "extra" {
  vps_id  = piratetm_vps.web.id
  country = "DE"
}
