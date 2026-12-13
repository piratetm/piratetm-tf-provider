terraform {
  required_providers {
    piratetm = {
      source  = "piratetm/piratetm"
      version = "~> 0.1"
    }
  }
}

# The token is read from PIRATETM_TOKEN: keep it out of configuration files.
# Issue it in the customer area: Profile -> API tokens (a write token).
provider "piratetm" {
  endpoint = "https://piratetm.com"

  # Optional: the project resources are created in when they name none.
  # project_id = "6a0f3c2e-58c1-4f4e-9d4a-1c2b3d4e5f60"
}
