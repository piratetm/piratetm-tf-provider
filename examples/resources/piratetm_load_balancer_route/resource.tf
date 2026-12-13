# HTTPS for www.example.com with a Let's Encrypt certificate, published in DNS.
resource "piratetm_load_balancer_route" "www" {
  load_balancer_id = piratetm_load_balancer.edge.id
  upstream_id      = piratetm_load_balancer_upstream.web.id
  name             = "www"
  hosts            = ["example.com", "www.example.com"]
  manage_dns       = true
}

# Plain TCP: PostgreSQL behind the load balancer, for the office only.
resource "piratetm_load_balancer_route" "pg" {
  load_balancer_id      = piratetm_load_balancer.edge.id
  upstream_id           = piratetm_load_balancer_upstream.pg.id
  name                  = "pg"
  layer                 = "stream"
  listen_port           = 5432
  allow_access_list_ids = [piratetm_access_list.office.id]
}
