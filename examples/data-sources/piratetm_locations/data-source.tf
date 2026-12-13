data "piratetm_locations" "europe" {}

output "locations" {
  value = [for l in data.piratetm_locations.europe.locations : "${l.id}: ${l.city}, ${l.country}"]
}
