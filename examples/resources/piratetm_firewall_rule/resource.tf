resource "piratetm_firewall_rule" "https" {
  group_id  = piratetm_firewall_group.web.id
  name      = "https"
  protocol  = "tcp"
  port_from = 443
  addresses = ["0.0.0.0/0", "::/0"]
}

resource "piratetm_firewall_rule" "ssh" {
  group_id        = piratetm_firewall_group.web.id
  name            = "ssh-from-office"
  protocol        = "tcp"
  port_from       = 22
  access_list_ids = [piratetm_access_list.office.id]
}
