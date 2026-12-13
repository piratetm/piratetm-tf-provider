# Changelog

All notable changes to this provider are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org).

## [Unreleased]

### Added

- Provider configuration with personal API tokens (`PIRATETM_TOKEN`), the site endpoint and a default project;
  automatic retries of rate-limited and temporarily failed requests.
- Projects: `piratetm_project`, data source `piratetm_project`.
- Catalog data sources: `piratetm_locations`, `piratetm_location`, `piratetm_tariffs`, `piratetm_tariff`,
  `piratetm_images`, `piratetm_image`, `piratetm_public_ip_countries`.
- Servers: `piratetm_vps` (rename, tariff and CPU share changes, reinstall and power state in place),
  `piratetm_vps_public_ip`, `piratetm_vps_disk`, `piratetm_vps_backup_policy`, `piratetm_ssh_key`;
  data source `piratetm_vps`.
- Networking: `piratetm_network`, `piratetm_firewall_group`, `piratetm_firewall_rule`, `piratetm_firewall_attachment`,
  `piratetm_firewall_placement`, `piratetm_access_list`; data source `piratetm_networks`.
- DNS: `piratetm_dns_account` (Cloudflare), `piratetm_dns_zone`, `piratetm_dns_record`; data source `piratetm_dns_zone`.
- Load balancing: `piratetm_load_balancer`, `piratetm_load_balancer_upstream`, `piratetm_load_balancer_route`.
- Managed services: `piratetm_database_cluster`, `piratetm_kubernetes_cluster`, `piratetm_nfs_server`,
  `piratetm_nfs_share`, `piratetm_vault_cluster`, `piratetm_identity_provider`, `piratetm_crowdsec_cluster`,
  `piratetm_vpn_server`, `piratetm_vpn_client`; data sources `piratetm_database_credentials`,
  `piratetm_kubernetes_kubeconfig`, `piratetm_identity_credentials`.
- Object storage: `piratetm_s3_bucket`, `piratetm_s3_bucket_key`; data source `piratetm_s3_storages`.
