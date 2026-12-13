data "piratetm_location" "gravelines" {
  country = "FR"
}

resource "piratetm_network" "backend" {
  name     = "backend"
  location = data.piratetm_location.gravelines.id
}
