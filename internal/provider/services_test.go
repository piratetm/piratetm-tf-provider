package provider

import (
	"fmt"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/piratetm/piratetm-tf-provider/internal/fakeapi"
)

func TestFirewall(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	config := `
resource "piratetm_vps" "web" {
  name      = "web"
  location  = "fr-gra"
  tariff_id = "t-start"
  image     = "debian-13"
}

resource "piratetm_firewall_group" "web" {
  name     = "web"
  location = "fr-gra"
}

resource "piratetm_firewall_rule" "https" {
  group_id  = piratetm_firewall_group.web.id
  name      = "https"
  protocol  = "tcp"
  port_from = %d
  addresses = ["0.0.0.0/0"]
  enabled   = %t
}

resource "piratetm_firewall_attachment" "web" {
  group_id = piratetm_firewall_group.web.id
  vps_id   = piratetm_vps.web.id
}
`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		CheckDestroy: func(*terraformState) error {
			if n := api.Groups(); n != 0 {
				return fmt.Errorf("%d firewall groups left", n)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				// The first group create is queued as an operation.
				Config: providerConfig(api) + fmt.Sprintf(config, 443, true),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrSet("piratetm_firewall_group.web", "id"),
					tfresource.TestCheckResourceAttr("piratetm_firewall_group.web", "description", "web"),
					tfresource.TestCheckResourceAttr("piratetm_firewall_group.web", "can_deny", "true"),
					tfresource.TestCheckResourceAttr("piratetm_firewall_rule.https", "state", "applied"),
					tfresource.TestCheckResourceAttr("piratetm_firewall_rule.https", "direction", "ingress"),
					tfresource.TestCheckNoResourceAttr("piratetm_firewall_rule.https", "port_to"),
					tfresource.TestCheckResourceAttrSet("piratetm_firewall_attachment.web", "server_id"),
				),
			},
			{
				// A rule changes in place and is turned off.
				Config: providerConfig(api) + fmt.Sprintf(config, 8443, false),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_firewall_rule.https", "port_from", "8443"),
					tfresource.TestCheckResourceAttr("piratetm_firewall_rule.https", "state", "disabled"),
				),
			},
			{
				// A create the gateway stopped waiting for is found, not made twice.
				PreConfig: api.StallNextGroupCreate,
				Config: providerConfig(api) + fmt.Sprintf(config, 8443, false) + `
resource "piratetm_firewall_group" "db" {
  name        = "db"
  description = "Database servers"
  location    = "fr-gra"
}

resource "piratetm_firewall_placement" "db" {
  group_id    = piratetm_firewall_group.db.id
  network_ids = ["default:c1"]
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_firewall_group.db", "description", "Database servers"),
					tfresource.TestCheckResourceAttr("piratetm_firewall_placement.db", "network_ids.#", "1"),
					func(*terraformState) error {
						if n := api.Groups(); n != 2 {
							return fmt.Errorf("%d groups, want 2", n)
						}
						return nil
					},
				),
			},
			{
				ResourceName:            "piratetm_firewall_rule.https",
				ImportState:             true,
				ImportStateIdFunc:       importID("piratetm_firewall_rule.https", "group_id", "id"),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"project_id", "timeouts"},
			},
		},
	})
}

// importID joins attributes of a resource into an import id.
func importID(name string, attrs ...string) tfresource.ImportStateIdFunc {
	return func(s *terraformState) (string, error) {
		r := s.RootModule().Resources[name]
		out := ""
		for i, a := range attrs {
			if i > 0 {
				out += "/"
			}
			out += r.Primary.Attributes[a]
		}
		return out, nil
	}
}

func TestAccessListAndDNS(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	config := `
resource "piratetm_access_list" "office" {
  name = "office"
  entries = [
    { kind = "cidr", value = "203.0.113.7/24", comment = %q },
    { kind = "ip", value = "198.51.100.10" },
    %s
  ]
}

resource "piratetm_dns_zone" "main" {
  name   = "example.com"
  dnssec = %t
}

resource "piratetm_dns_record" "www" {
  zone_id = piratetm_dns_zone.main.id
  name    = "www"
  type    = "A"
  values  = %s
}
`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		Steps: []tfresource.TestStep{
			{
				Config: providerConfig(api) + fmt.Sprintf(config, "HQ", `{ kind = "asn", value = "13335" },`, false,
					`["192.0.2.10", "192.0.2.11"]`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_access_list.office", "entries.#", "3"),
					tfresource.TestCheckResourceAttr("piratetm_access_list.office", "kind", "allow"),
					tfresource.TestCheckTypeSetElemNestedAttrs("piratetm_access_list.office", "entries.*",
						map[string]string{"kind": "cidr", "value": "203.0.113.7/24", "comment": "HQ"}),
					tfresource.TestCheckResourceAttr("piratetm_dns_zone.main", "account_id", "60"),
					tfresource.TestCheckResourceAttr("piratetm_dns_zone.main", "nameservers.#", "2"),
					tfresource.TestCheckResourceAttr("piratetm_dns_record.www", "fqdn", "www.example.com"),
					tfresource.TestCheckResourceAttr("piratetm_dns_record.www", "ttl", "300"),
				),
			},
			{
				// Entries are added, removed and recommented in place; the zone turns DNSSEC on.
				Config: providerConfig(api) + fmt.Sprintf(config, "Head office", "", true, `["192.0.2.20"]`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_access_list.office", "entries.#", "2"),
					tfresource.TestCheckTypeSetElemNestedAttrs("piratetm_access_list.office", "entries.*",
						map[string]string{"kind": "cidr", "comment": "Head office"}),
					tfresource.TestCheckResourceAttr("piratetm_dns_zone.main", "dnssec", "true"),
					tfresource.TestCheckResourceAttr("piratetm_dns_record.www", "values.#", "1"),
				),
			},
		},
	})
}

func TestManagedServices(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	config := `
resource "piratetm_database_cluster" "pg" {
  name      = "pg-main"
  engine    = "postgresql"
  tariff_id = "t-start"
  nodes     = %d
  cpu_share = %d
  postgresql = {
    database_name  = "app"
    database_owner = "app"
    extensions     = ["pg_trgm"]
  }
}

data "piratetm_database_credentials" "pg" {
  cluster_id = piratetm_database_cluster.pg.id
}

resource "piratetm_kubernetes_cluster" "k8s" {
  name = "prod"
  control_plane = {
    tariff_id = "t-large"
    count     = 1
  }
  pools = %s
}

resource "piratetm_vps" "app" {
  name      = "app"
  location  = "fr-gra"
  tariff_id = "t-start"
  image     = "debian-13"
}

resource "piratetm_load_balancer" "edge" {
  name      = "edge"
  tariff_id = "t-start"
  nodes     = %d
}

resource "piratetm_load_balancer_upstream" "app" {
  load_balancer_id  = piratetm_load_balancer.edge.id
  name              = "app"
  health_check_path = "/healthz"
  targets = [
    { server_id = piratetm_vps.app.server_id, port = 8080 },
  ]
}

resource "piratetm_load_balancer_route" "www" {
  load_balancer_id = piratetm_load_balancer.edge.id
  upstream_id      = piratetm_load_balancer_upstream.app.id
  name             = "www"
  hosts            = ["www.example.com"]
  manage_dns       = true
}
`
	pools2 := `{
    workers = { tariff_id = "t-start", count = 2, labels = { tier = "web" } }
  }`
	pools3 := `{
    workers = { tariff_id = "t-start", count = 3, labels = { tier = "web" } }
    batch   = { tariff_id = "t-large", count = 1, taints = ["batch=true:NoSchedule"] }
  }`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		Steps: []tfresource.TestStep{
			{
				Config: providerConfig(api) + fmt.Sprintf(config, 2, 100, pools2, 2),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_database_cluster.pg", "status", "ready"),
					tfresource.TestCheckResourceAttr("piratetm_database_cluster.pg", "version", "17.6"),
					tfresource.TestCheckResourceAttr("piratetm_database_cluster.pg", "location", "fr-gra"),
					tfresource.TestCheckResourceAttr("piratetm_database_cluster.pg", "endpoints.0.kind", "primary"),
					tfresource.TestCheckResourceAttr("data.piratetm_database_credentials.pg", "owner_username", "app"),
					tfresource.TestCheckResourceAttr("piratetm_kubernetes_cluster.k8s", "status", "ready"),
					tfresource.TestCheckResourceAttr("piratetm_kubernetes_cluster.k8s", "pools.workers.count", "2"),
					tfresource.TestCheckResourceAttr("piratetm_kubernetes_cluster.k8s", "pools.workers.labels.tier", "web"),
					tfresource.TestCheckResourceAttrSet("piratetm_kubernetes_cluster.k8s", "kubeconfig"),
					tfresource.TestCheckResourceAttr("piratetm_load_balancer.edge", "public_ips.#", "0"),
					tfresource.TestCheckResourceAttr("piratetm_load_balancer.edge", "nodes", "2"),
					tfresource.TestCheckResourceAttr("piratetm_load_balancer_route.www", "tls", "true"),
				),
			},
			{
				// Scale out the database, add a pool and scale the workers, grow the load balancer.
				Config: providerConfig(api) + fmt.Sprintf(config, 3, 50, pools3, 3),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_database_cluster.pg", "nodes", "3"),
					tfresource.TestCheckResourceAttr("piratetm_database_cluster.pg", "cpu_share", "50"),
					tfresource.TestCheckResourceAttr("piratetm_kubernetes_cluster.k8s", "pools.%", "2"),
					tfresource.TestCheckResourceAttr("piratetm_kubernetes_cluster.k8s", "pools.workers.count", "3"),
					tfresource.TestCheckResourceAttr("piratetm_kubernetes_cluster.k8s", "pools.batch.taints.#", "1"),
					tfresource.TestCheckResourceAttr("piratetm_load_balancer.edge", "nodes", "3"),
				),
			},
			{
				// Back: a replica goes, the batch pool is removed.
				Config: providerConfig(api) + fmt.Sprintf(config, 2, 50, pools2, 2),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_database_cluster.pg", "nodes", "2"),
					tfresource.TestCheckResourceAttr("piratetm_kubernetes_cluster.k8s", "pools.%", "1"),
					tfresource.TestCheckResourceAttr("piratetm_load_balancer.edge", "nodes", "2"),
				),
			},
			{
				// A pool's tariff cannot change in place: the plan says how to do it.
				Config: providerConfig(api) + fmt.Sprintf(config, 2, 50, `{
    workers = { tariff_id = "t-large", count = 2, labels = { tier = "web" } }
  }`, 2),
				PlanOnly:    true,
				ExpectError: regexpMust(`(?s)Pool cannot change in place.*under\s+a\s+new\s+name`),
			},
		},
	})
}
