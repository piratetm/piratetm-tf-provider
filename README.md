# Terraform Provider for PirateTM

Manage your [PirateTM](https://piratetm.com) cloud infrastructure as code with [Terraform](https://www.terraform.io)
or [OpenTofu](https://opentofu.org): virtual servers, private networks, firewalls, access lists, public addresses, DNS,
S3 buckets, load balancers, VPN servers and managed clusters (PostgreSQL and other databases, Kubernetes, NFS,
Vault/OpenBao, Keycloak/authentik/OpenLDAP, CrowdSec).

```terraform
terraform {
  required_providers {
    piratetm = {
      source  = "piratetm/piratetm"
      version = "~> 0.1"
    }
  }
}

provider "piratetm" {}  # reads PIRATETM_TOKEN

data "piratetm_location" "fr" {
  country = "FR"
}

data "piratetm_tariff" "small" {
  service    = "vps"
  location   = data.piratetm_location.fr.id
  min_ram_mb = 2048
}

data "piratetm_image" "debian" {
  location  = data.piratetm_location.fr.id
  tariff_id = data.piratetm_tariff.small.id
  family    = "debian"
}

resource "piratetm_ssh_key" "me" {
  name       = "me"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "piratetm_vps" "web" {
  name              = "web-1"
  location          = data.piratetm_location.fr.id
  tariff_id         = data.piratetm_tariff.small.id
  image             = data.piratetm_image.debian.id
  ssh_key_ids       = [piratetm_ssh_key.me.id]
  public_ip_country = "FR"
}

output "ip" {
  value = piratetm_vps.web.ipv4_address
}
```

More, from a single server to multi-environment setups built from modules:
[piratetm/piratetm-tf-examples](https://github.com/piratetm/piratetm-tf-examples).

## Documentation

The reference of every resource and data source is in [`docs/`](docs/) (also published on the Terraform Registry).
Start with [`docs/index.md`](docs/index.md): authentication, projects, timeouts and importing.

## Authentication

Issue a personal API token in the customer area: **Profile → API tokens** (a *write* token to change resources), then:

```shell
export PIRATETM_TOKEN="tvp_..."
terraform init
terraform apply
```

| Setting | Environment variable | Default |
|---|---|---|
| `token` | `PIRATETM_TOKEN` | — (required) |
| `endpoint` | `PIRATETM_ENDPOINT` | `https://piratetm.com` |
| `project_id` | `PIRATETM_PROJECT_ID` | the account's default project |
| `max_retries` | — | `5` |

## Resources

| Area | Resources | Data sources |
|---|---|---|
| Projects | `piratetm_project` | `piratetm_project` |
| Catalog | — | `piratetm_locations`, `piratetm_location`, `piratetm_tariffs`, `piratetm_tariff`, `piratetm_images`, `piratetm_image`, `piratetm_public_ip_countries`, `piratetm_s3_storages` |
| Servers | `piratetm_vps`, `piratetm_vps_public_ip`, `piratetm_vps_disk`, `piratetm_vps_backup_policy`, `piratetm_ssh_key` | `piratetm_vps` |
| Networking | `piratetm_network`, `piratetm_firewall_group`, `piratetm_firewall_rule`, `piratetm_firewall_attachment`, `piratetm_firewall_placement`, `piratetm_access_list` | `piratetm_networks` |
| DNS | `piratetm_dns_account`, `piratetm_dns_zone`, `piratetm_dns_record` | `piratetm_dns_zone` |
| Load balancing | `piratetm_load_balancer`, `piratetm_load_balancer_upstream`, `piratetm_load_balancer_route` | — |
| Databases | `piratetm_database_cluster` | `piratetm_database_credentials` |
| Kubernetes | `piratetm_kubernetes_cluster` | `piratetm_kubernetes_kubeconfig` |
| Storage | `piratetm_s3_bucket`, `piratetm_s3_bucket_key`, `piratetm_nfs_server`, `piratetm_nfs_share` | — |
| Security | `piratetm_vault_cluster`, `piratetm_identity_provider`, `piratetm_crowdsec_cluster`, `piratetm_vpn_server`, `piratetm_vpn_client` | `piratetm_identity_credentials` |

## Developing the provider

Requirements: [Go](https://go.dev) (the version in [`go.mod`](go.mod)) and Terraform ≥ 1.5 or OpenTofu ≥ 1.6 for the tests.

```shell
make build      # compile
make test       # unit and acceptance tests against an in-process fake API
make docs       # regenerate docs/ from the schemas, templates/ and examples/
make install    # build into ~/go/bin for a dev_overrides setup
```

To try a local build, point Terraform at it in `~/.terraformrc`:

```hcl
provider_installation {
  dev_overrides {
    "piratetm/piratetm" = "/Users/you/go/bin"
  }
  direct {}
}
```

The tests run real Terraform against [`internal/fakeapi`](internal/fakeapi), an in-memory stand-in for the PirateTM API
that follows its answers (including asynchronous work). See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull
request.

## License

[Mozilla Public License 2.0](LICENSE).
