resource "piratetm_vault_cluster" "secrets" {
  name              = "secrets"
  tariff_id         = data.piratetm_tariff.vault.id
  nodes             = 3
  reveal_root_token = true
}
