# Every server on the backend network follows the group, new ones too.
resource "piratetm_firewall_placement" "db" {
  group_id    = piratetm_firewall_group.db.id
  network_ids = [piratetm_network.backend.id]
}
