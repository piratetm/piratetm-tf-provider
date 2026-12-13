resource "piratetm_vpn_server" "office" {
  name        = "office"
  tariff_id   = data.piratetm_tariff.vpn.id
  protocol    = "wireguard"
  hubs        = 2
  dns_servers = ["1.1.1.1"]
}
