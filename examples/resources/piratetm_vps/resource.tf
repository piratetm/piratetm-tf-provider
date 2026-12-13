data "piratetm_location" "gravelines" {
  country = "FR"
}

data "piratetm_tariff" "small" {
  service    = "vps"
  location   = data.piratetm_location.gravelines.id
  min_cpu    = 2
  min_ram_mb = 4096
}

data "piratetm_image" "debian" {
  location  = data.piratetm_location.gravelines.id
  tariff_id = data.piratetm_tariff.small.id
  family    = "debian"
}

resource "piratetm_ssh_key" "laptop" {
  name       = "laptop"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "piratetm_vps" "web" {
  name        = "web-1"
  location    = data.piratetm_location.gravelines.id
  tariff_id   = data.piratetm_tariff.small.id
  image       = data.piratetm_image.debian.id
  ssh_key_ids = [piratetm_ssh_key.laptop.id]

  # A public IPv4 address of a country, attached once the server runs.
  public_ip_country = "FR"

  user_data = <<-EOT
    #cloud-config
    packages: [nginx]
  EOT
}

output "web_ip" {
  value = piratetm_vps.web.ipv4_address
}
