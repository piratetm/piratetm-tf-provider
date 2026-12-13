resource "piratetm_firewall_attachment" "web" {
  group_id = piratetm_firewall_group.web.id
  vps_id   = piratetm_vps.web.id
}
