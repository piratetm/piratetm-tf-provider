resource "piratetm_identity_provider" "sso" {
  name                = "sso"
  engine              = "keycloak"
  tariff_id           = data.piratetm_tariff.identity.id
  nodes               = 2
  database_cluster_id = piratetm_database_cluster.main.id
  hostname            = "sso.example.com"
  realm               = "main"
  display_name        = "Example SSO"
}
