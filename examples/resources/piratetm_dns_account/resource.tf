variable "cloudflare_token" {
  type      = string
  sensitive = true
}

resource "piratetm_dns_account" "cloudflare" {
  name      = "Main Cloudflare"
  api_token = var.cloudflare_token
}
