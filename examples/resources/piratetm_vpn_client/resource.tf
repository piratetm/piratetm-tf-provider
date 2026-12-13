resource "piratetm_vpn_client" "alice" {
  server_id = piratetm_vpn_server.office.id
  name      = "alice-laptop"
}

resource "local_sensitive_file" "alice" {
  content  = piratetm_vpn_client.alice.config
  filename = "${path.module}/${piratetm_vpn_client.alice.filename}"
}
