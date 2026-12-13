resource "piratetm_load_balancer" "edge" {
  name      = "edge"
  tariff_id = data.piratetm_tariff.balancer.id
  nodes     = 2
  engine    = "haproxy"
}

output "edge_ips" {
  value = piratetm_load_balancer.edge.public_ips
}
