# The newest Ubuntu image a server of the tariff can have there.
data "piratetm_image" "ubuntu" {
  location  = "fr-gravelines"
  tariff_id = data.piratetm_tariff.small.id
  family    = "ubuntu"
}
