# A zone of a connected Cloudflare account, or a platform DNS zone.
data "piratetm_dns_zone" "example" {
  name = "example.org"
}
