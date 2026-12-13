resource "piratetm_load_balancer_upstream" "web" {
  load_balancer_id  = piratetm_load_balancer.edge.id
  name              = "web"
  health_check_path = "/healthz"

  targets = [for s in piratetm_vps.web : {
    server_id = s.server_id
    port      = 8080
  }]
}
