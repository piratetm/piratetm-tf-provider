# The cheapest VPS tariff with at least 2 vCPU and 4 GB of memory.
data "piratetm_tariff" "small" {
  service    = "vps"
  min_cpu    = 2
  min_ram_mb = 4096
}
