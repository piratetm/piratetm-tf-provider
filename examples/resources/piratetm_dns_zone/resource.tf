resource "piratetm_dns_zone" "main" {
  name = "example.com"
}

output "name_servers" {
  value = piratetm_dns_zone.main.nameservers
}
