resource "piratetm_crowdsec_cluster" "guard" {
  name         = "guard"
  tariff_id    = data.piratetm_tariff.crowdsec.id
  ban_duration = "4h"
  collections  = ["crowdsecurity/linux", "crowdsecurity/nginx"]
}
