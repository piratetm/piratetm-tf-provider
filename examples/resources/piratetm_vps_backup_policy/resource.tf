resource "piratetm_vps_backup_policy" "nightly" {
  vps_id   = piratetm_vps.web.id
  every    = "daily"
  at       = "03:00"
  timezone = "Europe/Berlin"
  keep     = 7
}
