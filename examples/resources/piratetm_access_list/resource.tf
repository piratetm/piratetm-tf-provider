resource "piratetm_access_list" "office" {
  name        = "office"
  description = "Office and VPN exits"

  entries = [
    { kind = "cidr", value = "203.0.113.0/24", comment = "HQ" },
    { kind = "ip", value = "198.51.100.10", comment = "VPN exit" },
  ]
}
