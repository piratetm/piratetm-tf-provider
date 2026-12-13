data "piratetm_identity_credentials" "sso" {
  provider_id = piratetm_identity_provider.sso.id
}
