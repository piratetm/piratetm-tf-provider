resource "piratetm_dns_record" "www" {
  zone_id = piratetm_dns_zone.main.id
  name    = "www"
  type    = "A"
  values  = [piratetm_vps.web.ipv4_address]
  ttl     = 300
}

resource "piratetm_dns_record" "mail" {
  zone_id = piratetm_dns_zone.main.id
  name    = "@"
  type    = "MX"
  values  = ["10 mail.example.com"]
}
