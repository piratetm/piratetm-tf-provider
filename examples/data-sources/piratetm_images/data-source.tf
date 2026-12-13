data "piratetm_images" "all" {
  location  = "fr-gravelines"
  tariff_id = data.piratetm_tariff.small.id
}
