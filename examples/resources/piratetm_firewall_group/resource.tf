resource "piratetm_firewall_group" "web" {
  name        = "web"
  description = "Public web servers"
  location    = "fr-gravelines"
}
