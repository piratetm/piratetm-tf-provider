package provider

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/piratetm/piratetm-tf-provider/internal/fakeapi"
)

func TestMain(m *testing.M) {
	// Waits poll the fake API without delay.
	pollInterval = 10 * time.Millisecond
	networkInUseGrace = 200 * time.Millisecond
	publicIPWait = 2 * time.Second
	os.Exit(m.Run())
}

type terraformState = terraform.State

var regexpMust = regexp.MustCompile

var testFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"piratetm": providerserver.NewProtocol6WithError(New("test")()),
}

// providerConfig points the provider at a fake API.
func providerConfig(api *fakeapi.Server) string {
	return fmt.Sprintf(`
provider "piratetm" {
  endpoint = %q
  token    = %q
}
`, api.URL, fakeapi.Token)
}

func TestSchemasAreValid(t *testing.T) {
	ctx := context.Background()
	p := New("test")()
	for _, f := range p.Resources(ctx) {
		r := f()
		var meta resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "piratetm"}, &meta)
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", meta.TypeName, resp.Diagnostics)
		}
		if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
			t.Fatalf("%s: %v", meta.TypeName, diags)
		}
		if resp.Schema.MarkdownDescription == "" {
			t.Errorf("%s has no description", meta.TypeName)
		}
	}
	for _, f := range p.DataSources(ctx) {
		d := f()
		var meta datasource.MetadataResponse
		d.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "piratetm"}, &meta)
		var resp datasource.SchemaResponse
		d.Schema(ctx, datasource.SchemaRequest{}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", meta.TypeName, resp.Diagnostics)
		}
		if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
			t.Fatalf("%s: %v", meta.TypeName, diags)
		}
	}
}

func TestDataSources(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		Steps: []tfresource.TestStep{{
			Config: providerConfig(api) + `
data "piratetm_locations" "all" {}
data "piratetm_location" "de" { country = "de" }
data "piratetm_tariffs" "vps" { service = "vps" }
data "piratetm_tariff" "small" {
  service    = "vps"
  min_ram_mb = 1024
}
data "piratetm_tariff" "large" {
  service = "vps"
  name    = "large"
}
data "piratetm_images" "all" {
  location  = data.piratetm_location.de.id
  tariff_id = data.piratetm_tariff.small.id
}
data "piratetm_image" "debian" {
  location  = data.piratetm_location.de.id
  tariff_id = data.piratetm_tariff.small.id
  family    = "debian"
}
data "piratetm_public_ip_countries" "fr" { location = "fr-gra" }
data "piratetm_networks" "all" {}
data "piratetm_project" "current" {}
`,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("data.piratetm_locations.all", "locations.#", "2"),
				tfresource.TestCheckResourceAttr("data.piratetm_location.de", "id", "de-fra"),
				tfresource.TestCheckResourceAttr("data.piratetm_location.de", "media.#", "2"),
				tfresource.TestCheckResourceAttr("data.piratetm_tariffs.vps", "tariffs.0.name", "Start"),
				tfresource.TestCheckResourceAttr("data.piratetm_tariff.small", "id", "t-start"),
				tfresource.TestCheckResourceAttr("data.piratetm_tariff.large", "id", "t-large"),
				tfresource.TestCheckResourceAttr("data.piratetm_tariff.large", "ram_mb", "8192"),
				tfresource.TestCheckResourceAttr("data.piratetm_images.all", "images.#", "4"),
				tfresource.TestCheckResourceAttr("data.piratetm_images.all", "images.3.windows", "true"),
				tfresource.TestCheckResourceAttr("data.piratetm_image.debian", "id", "debian-13"),
				tfresource.TestCheckResourceAttr("data.piratetm_public_ip_countries.fr", "countries.1.waitable", "true"),
				tfresource.TestCheckResourceAttr("data.piratetm_networks.all", "networks.0.id", "default:c1"),
				tfresource.TestCheckResourceAttr("data.piratetm_project.current", "id", fakeapi.DefaultProject),
			),
		}},
	})
}

const vpsConfig = `
resource "piratetm_ssh_key" "me" {
  name       = "laptop"
  public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample me@laptop"
}

resource "piratetm_network" "back" {
  name     = "backend"
  location = "fr-gra"
}

resource "piratetm_vps" "web" {
  name              = %q
  location          = "fr-gra"
  tariff_id         = %q
  image             = %q
  cpu_share         = %d
  power_state       = %q
  ssh_key_ids       = [piratetm_ssh_key.me.id]
  network_id        = piratetm_network.back.id
  public_ip_country = "DE"
  user_data         = "#cloud-config\npackages: [nginx]\n"
}
`

func TestVPSLifecycle(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	var firstID string
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		CheckDestroy: func(_ *terraformState) error {
			if n := api.Servers(); n != 0 {
				return fmt.Errorf("%d servers left", n)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: providerConfig(api) + fmt.Sprintf(vpsConfig, "web-1", "t-start", "debian-12", 100, "running"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "status", "running"),
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "project_id", fakeapi.DefaultProject),
					tfresource.TestCheckResourceAttrSet("piratetm_vps.web", "server_id"),
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "public_ipv4.#", "1"),
					tfresource.TestCheckResourceAttrSet("piratetm_vps.web", "ipv4_address"),
					tfresource.TestCheckResourceAttrSet("piratetm_vps.web", "private_ipv4"),
					tfresource.TestCheckResourceAttr("piratetm_network.back", "status", "ready"),
					tfresource.TestCheckResourceAttrSet("piratetm_ssh_key.me", "fingerprint"),
					func(s *terraformState) error {
						firstID = s.RootModule().Resources["piratetm_vps.web"].Primary.ID
						return nil
					},
				),
			},
			{
				// Rename, another tariff, a CPU share, stopped: in place.
				Config: providerConfig(api) + fmt.Sprintf(vpsConfig, "web-renamed", "t-large", "debian-12", 50, "stopped"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "name", "web-renamed"),
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "cpu_share", "50"),
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "status", "stopped"),
					sameID("piratetm_vps.web", &firstID),
					func(*terraformState) error {
						if got := api.VPSField(firstID, "tariff"); got != "t-large" {
							return fmt.Errorf("tariff %v", got)
						}
						return nil
					},
				),
			},
			{
				// A new image reinstalls the same server.
				Config: providerConfig(api) + fmt.Sprintf(vpsConfig, "web-renamed", "t-large", "debian-13", 50, "running"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "image", "debian-13"),
					tfresource.TestCheckResourceAttr("piratetm_vps.web", "status", "running"),
					sameID("piratetm_vps.web", &firstID),
					func(*terraformState) error {
						if got := api.VPSField(firstID, "image"); got != "debian-13" {
							return fmt.Errorf("image %v", got)
						}
						return nil
					},
				),
			},
			{
				ResourceName:      "piratetm_vps.web",
				ImportState:       true,
				ImportStateVerify: true,
				// Order arguments the platform does not report back.
				ImportStateVerifyIgnore: []string{"location", "tariff_id", "image", "ssh_key_ids", "network_id",
					"public_ip_country", "user_data", "password", "timeouts"},
			},
			{
				// Changing a create-time argument replaces the server.
				Config: providerConfig(api) + `
resource "piratetm_vps" "web" {
  name      = "web-renamed"
  location  = "de-fra"
  tariff_id = "t-large"
  image     = "debian-13"
}
`,
				Check: func(s *terraformState) error {
					if s.RootModule().Resources["piratetm_vps.web"].Primary.ID == firstID {
						return fmt.Errorf("the server was not replaced")
					}
					return nil
				},
			},
		},
	})
}

func sameID(name string, want *string) tfresource.TestCheckFunc {
	return func(s *terraformState) error {
		if got := s.RootModule().Resources[name].Primary.ID; got != *want {
			return fmt.Errorf("%s was replaced: %s → %s", name, *want, got)
		}
		return nil
	}
}

// TestImportedVPSIsAdopted: applying a configuration to an imported server
// must neither replace nor reinstall it, although its state cannot know the
// order arguments (location, tariff, image).
func TestImportedVPSIsAdopted(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	id := api.AddServer("legacy", "debian-12")
	cfg := providerConfig(api) + fmt.Sprintf(`
import {
  to = piratetm_vps.adopted
  id = %q
}

resource "piratetm_vps" "adopted" {
  name      = "legacy"
  location  = "fr-gra"
  tariff_id = "t-start"
  image     = "debian-13"
}
`, id)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		Steps: []tfresource.TestStep{
			{
				Config: cfg,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_vps.adopted", "id", id),
					tfresource.TestCheckResourceAttr("piratetm_vps.adopted", "image", "debian-13"),
					func(*terraformState) error {
						if got := api.VPSField(id, "image"); got != "debian-12" {
							return fmt.Errorf("the imported server was reinstalled: %v", got)
						}
						return nil
					},
				),
			},
			{
				// Adopted: a later change of the image is a real reinstall.
				Config: strings.Replace(cfg, `"debian-13"`, `"ubuntu-24.04"`, 1),
				Check: func(*terraformState) error {
					if got := api.VPSField(id, "image"); got != "ubuntu-24.04" {
						return fmt.Errorf("image %v", got)
					}
					return nil
				},
			},
		},
	})
}

func TestVPSExtras(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	base := `
resource "piratetm_vps" "db" {
  name      = "db-1"
  location  = "fr-gra"
  tariff_id = "t-start"
  image     = "debian-13"
}

resource "piratetm_vps_public_ip" "extra" {
  vps_id  = piratetm_vps.db.id
  country = "de"
}

resource "piratetm_vps_disk" "data" {
  vps_id  = piratetm_vps.db.id
  size_gb = %d
}

resource "piratetm_vps_backup_policy" "nightly" {
  vps_id   = piratetm_vps.db.id
  every    = %q
  at       = "03:00"
  weekdays = %s
  keep     = 7
}
`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		Steps: []tfresource.TestStep{
			{
				Config: providerConfig(api) + fmt.Sprintf(base, 50, "daily", "null"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_vps_public_ip.extra", "status", "applied"),
					tfresource.TestCheckResourceAttrSet("piratetm_vps_public_ip.extra", "address"),
					tfresource.TestCheckResourceAttr("piratetm_vps_disk.data", "key", "scsi1"),
					tfresource.TestCheckResourceAttr("piratetm_vps_backup_policy.nightly", "timezone", "UTC"),
					tfresource.TestCheckResourceAttr("piratetm_vps_backup_policy.nightly", "enabled", "true"),
					tfresource.TestCheckResourceAttr("piratetm_vps.db", "public_ipv4.#", "0"),
				),
			},
			{
				// The VPS sees the extra address on refresh; the disk grows in place.
				Config: providerConfig(api) + fmt.Sprintf(base, 80, "weekly", "[0, 3]"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_vps_disk.data", "size_gb", "80"),
					tfresource.TestCheckResourceAttr("piratetm_vps_disk.data", "key", "scsi1"),
					tfresource.TestCheckResourceAttr("piratetm_vps_backup_policy.nightly", "weekdays.#", "2"),
					tfresource.TestCheckResourceAttr("piratetm_vps.db", "public_ipv4.#", "1"),
				),
			},
			{
				ResourceName:            "piratetm_vps_disk.data",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"project_id"},
			},
		},
	})
}

func TestProjectLifecycle(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		Steps: []tfresource.TestStep{
			{
				Config: providerConfig(api) + `
resource "piratetm_project" "staging" {
  name = "staging"
}

resource "piratetm_ssh_key" "ci" {
  project_id = piratetm_project.staging.id
  name       = "ci"
  public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample ci"
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_project.staging", "status", "ready"),
					tfresource.TestCheckResourceAttr("piratetm_project.staging", "currency", "EUR"),
					tfresource.TestCheckResourceAttr("piratetm_project.staging", "description", ""),
					tfresource.TestCheckResourceAttrPair("piratetm_ssh_key.ci", "project_id", "piratetm_project.staging", "id"),
				),
			},
			{
				Config: providerConfig(api) + `
resource "piratetm_project" "staging" {
  name        = "staging-eu"
  description = "Pre-production"
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("piratetm_project.staging", "name", "staging-eu"),
					tfresource.TestCheckResourceAttr("piratetm_project.staging", "description", "Pre-production"),
				),
			},
			{
				ResourceName:            "piratetm_project.staging",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts", "status"},
			},
		},
	})
}

func TestBadTokenIsReported(t *testing.T) {
	api := fakeapi.New()
	defer api.Close()
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testFactories,
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf(`
provider "piratetm" {
  endpoint = %q
  token    = "tvp_wrong"
}
data "piratetm_locations" "all" {}
`, api.URL),
			ExpectError: regexpMust(`(?s)invalid_token.*Profile → API tokens`),
		}},
	})
}
