package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerResource(func() resource.Resource { return &identityResource{} })
	registerDataSource(func() datasource.DataSource { return &identityCredentialsDataSource{} })
	registerResource(func() resource.Resource { return &crowdsecResource{} })
}

// ---------------------------------------------------------------- identity

type identityResource struct{ base }

type identityModel struct {
	ID                types.String   `tfsdk:"id"`
	ProjectID         types.String   `tfsdk:"project_id"`
	Name              types.String   `tfsdk:"name"`
	Engine            types.String   `tfsdk:"engine"`
	TariffID          types.String   `tfsdk:"tariff_id"`
	Location          types.String   `tfsdk:"location"`
	Version           types.String   `tfsdk:"version"`
	Nodes             types.Int64    `tfsdk:"nodes"`
	NetworkID         types.String   `tfsdk:"network_id"`
	DatabaseClusterID types.String   `tfsdk:"database_cluster_id"`
	Hostname          types.String   `tfsdk:"hostname"`
	ZoneID            types.String   `tfsdk:"zone_id"`
	Realm             types.String   `tfsdk:"realm"`
	AdminUser         types.String   `tfsdk:"admin_user"`
	AdminEmail        types.String   `tfsdk:"admin_email"`
	DisplayName       types.String   `tfsdk:"display_name"`
	LDAPDomain        types.String   `tfsdk:"ldap_domain"`
	CPUShare          types.Int64    `tfsdk:"cpu_share"`
	Status            types.String   `tfsdk:"status"`
	Issuer            types.String   `tfsdk:"issuer"`
	AdminConsole      types.String   `tfsdk:"admin_console_url"`
	LDAPSURL          types.String   `tfsdk:"ldaps_url"`
	BaseDN            types.String   `tfsdk:"base_dn"`
	CACert            types.String   `tfsdk:"ca_cert"`
	Timeouts          timeouts.Value `tfsdk:"timeouts"`
}

func (r *identityResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_identity_provider"
}

func (r *identityResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new provider.", "Changing it creates a new provider.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A managed identity provider: Keycloak, authentik or OpenLDAP, optionally published at its own host name " +
			"through a load balancer of its own with a certificate.\n\n" +
			"Keycloak and authentik with more than one node keep their data in a PostgreSQL `piratetm_database_cluster` of the project " +
			"(`database_cluster_id`). In place: `nodes`, `version`, `display_name` and `cpu_share`. " +
			"Read the administrator's password with the `piratetm_identity_credentials` data source.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Provider id (`idc-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name: 3–32 lowercase letters, digits and `-`, starting with a letter.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: replace,
			},
			"engine": schema.StringAttribute{
				Required: true, MarkdownDescription: "`keycloak`, `authentik` or `openldap`.",
				Validators:    []validator.String{stringvalidator.OneOf("keycloak", "authentik", "openldap")},
				PlanModifiers: replace,
			},
			"tariff_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Identity tariff (`service = \"identity\"`). Changing it creates a new provider.",
				PlanModifiers: replace,
			},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new provider.", "Changing it creates a new provider.")},
			},
			"version": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Engine version (default — the latest stable). A newer one is applied in place.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"nodes": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Nodes, 1–7 (default — the tariff's). Changed in place.",
				Validators:    []validator.Int64{int64validator.Between(1, 7)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"network_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Private network (default — the project network of the location).", PlanModifiers: replace,
			},
			"database_cluster_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "PostgreSQL `piratetm_database_cluster` holding the data of a Keycloak or authentik provider with several nodes.",
				PlanModifiers:       replace,
			},
			"hostname": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Publish the provider at this name (in a DNS zone of the project) with a certificate.",
				PlanModifiers: replace,
			},
			"zone_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "DNS zone holding `hostname` (default — the longest matching zone).", PlanModifiers: replace,
			},
			"realm": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Keycloak: the realm made for applications (default `main`).", PlanModifiers: replace,
			},
			"admin_user": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Keycloak: the administrator's user name (default `admin`).", PlanModifiers: replace,
			},
			"admin_email": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Email of the administrator.", PlanModifiers: replace,
			},
			"display_name": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Title of the sign-in pages (at most 120 characters). Changed in place.",
				Validators: []validator.String{stringvalidator.LengthAtMost(120)},
			},
			"ldap_domain": schema.StringAttribute{
				Optional: true, MarkdownDescription: "OpenLDAP: the directory domain, e.g. `example.com` (required for `openldap`).",
				PlanModifiers: replace,
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share, 10–100 % (default 100).",
				Validators:    []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"status":            schema.StringAttribute{Computed: true, MarkdownDescription: "`provisioning`, `ready`, `degraded`, `offline`, `failed` or `deleting`."},
			"issuer":            schema.StringAttribute{Computed: true, MarkdownDescription: "OpenID Connect issuer of the application realm."},
			"admin_console_url": schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the administration console."},
			"ldaps_url":         schema.StringAttribute{Computed: true, MarkdownDescription: "OpenLDAP: LDAPS address."},
			"base_dn":           schema.StringAttribute{Computed: true, MarkdownDescription: "OpenLDAP: base DN of the directory."},
			"ca_cert":           computedString("CA certificate of the nodes (PEM)."),
		},
	}
}

func (r *identityResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("provider")(ctx, req, resp)
}

func (m *identityModel) fill(c client.IdentityCluster) {
	m.ID = types.StringValue(c.ID)
	m.Name = types.StringValue(c.Name)
	m.Engine = types.StringValue(c.Engine)
	m.Version = types.StringValue(c.Version)
	m.Status = types.StringValue(c.Status)
	m.CACert = types.StringValue(c.CACert)
	m.TariffID = keepIfNull(m.TariffID, idOrNull(c.Tariff))
	m.Location = keepIfNull(m.Location, locationOrNull(c.Location))
	nodes := c.NodesTarget
	if nodes == 0 {
		nodes = c.DesiredNodes
	}
	if nodes > 0 {
		m.Nodes = types.Int64Value(int64(nodes))
	} else if m.Nodes.IsUnknown() {
		m.Nodes = types.Int64Null()
	}
	e := c.Endpoints
	if e == nil {
		e = &client.IdentityEndpoints{}
	}
	m.Issuer, m.AdminConsole = types.StringValue(e.Issuer), types.StringValue(e.AdminConsole)
	m.LDAPSURL, m.BaseDN = types.StringValue(e.LDAPS), types.StringValue(e.BaseDN)
}

func (r *identityResource) reader(project, id string) func(context.Context) (managedState, error) {
	return func(ctx context.Context) (managedState, error) {
		d, err := r.client.GetIdentityCluster(ctx, project, id)
		if err != nil {
			return managedState{}, err
		}
		return managedState{status: d.Cluster.Status, message: d.Cluster.StatusMessage, op: d.Operation}, nil
	}
}

func (r *identityResource) refresh(ctx context.Context, project string, m *identityModel, diags *diag.Diagnostics) bool {
	d, err := r.client.GetIdentityCluster(ctx, project, m.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		addError(diags, "Cannot read the identity provider", err)
		return true
	}
	m.fill(d.Cluster)
	if share, err := r.client.GetManagedCPUShare(ctx, project, "identity", m.ID.ValueString(), ""); err == nil && share.CPUShare > 0 {
		m.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if m.CPUShare.IsUnknown() || m.CPUShare.IsNull() {
		m.CPUShare = types.Int64Value(100)
	}
	return true
}

func (r *identityResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan identityModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 60*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	body := map[string]any{"tariff_id": plan.TariffID.ValueString(), "name": plan.Name.ValueString(), "engine": plan.Engine.ValueString()}
	putString(body, "location", plan.Location)
	putString(body, "version", plan.Version)
	putString(body, "network_id", plan.NetworkID)
	putInt(body, "nodes", plan.Nodes)
	putInt(body, "cpu_share", plan.CPUShare)
	opts := map[string]any{}
	putString(opts, "realm", plan.Realm)
	putString(opts, "admin_user", plan.AdminUser)
	putString(opts, "admin_email", plan.AdminEmail)
	putString(opts, "display_name", plan.DisplayName)
	if len(opts) > 0 && plan.Engine.ValueString() != "openldap" {
		body["options"] = opts
	}
	if d := plan.LDAPDomain.ValueString(); d != "" {
		body["ldap"] = map[string]any{"domain": d}
	}
	if db := plan.DatabaseClusterID.ValueString(); db != "" {
		body["database"] = map[string]any{"cluster_id": db}
	}
	if host := plan.Hostname.ValueString(); host != "" {
		access := map[string]any{"hostname": host}
		if z := client.ParseID(plan.ZoneID.ValueString()); z > 0 {
			access["zone_id"] = z
		}
		body["access"] = access
	}
	// The PostgreSQL role is provisioned for a while: the same order continues it.
	var raw []byte
	err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		raw, err = r.client.OrderManaged(ctx, project, "identity", body)
		if client.HasCode(err, "database_preparing") {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the identity provider", err)
		return
	}
	var created client.IdentityDetail
	if err := json.Unmarshal(raw, &created); err != nil || created.Cluster.ID == "" {
		addError(&resp.Diagnostics, "Cannot create the identity provider", fmt.Errorf("the answer names no provider: %v", err))
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(created.Cluster)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = types.Int64Value(100)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if err := waitManagedUp(ctx, r.reader(project, created.Cluster.ID)); err != nil {
		addError(&resp.Diagnostics, "The identity provider did not become ready", err)
		return
	}
	r.refresh(ctx, project, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *identityResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state identityModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	if !r.refresh(ctx, project, &state, &resp.Diagnostics) || state.Status.ValueString() == "deleting" {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *identityResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state identityModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 60*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	read := r.reader(project, id)
	step := func(what string, call func() error) bool {
		if err := call(); err != nil {
			addError(&resp.Diagnostics, "Cannot change the "+what+" of the identity provider", err)
			return false
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The "+what+" change did not finish", err)
			return false
		}
		return true
	}
	if !plan.Version.IsUnknown() && !plan.Version.IsNull() && !plan.Version.Equal(state.Version) &&
		!step("version", func() error { return r.client.UpgradeIdentityCluster(ctx, project, id, plan.Version.ValueString()) }) {
		return
	}
	if !plan.DisplayName.Equal(state.DisplayName) && plan.DisplayName.ValueString() != "" {
		if err := r.client.SetIdentityDisplayName(ctx, project, id, plan.DisplayName.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot change the display name", err)
			return
		}
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) &&
		!step("CPU share", func() error {
			return r.client.SetManagedCPUShare(ctx, project, "identity", id, "", int(plan.CPUShare.ValueInt64()))
		}) {
		return
	}
	if !plan.Nodes.IsUnknown() && !plan.Nodes.Equal(state.Nodes) {
		want, have := int(plan.Nodes.ValueInt64()), int(state.Nodes.ValueInt64())
		if want > have && !step("node count", func() error { return r.client.AddIdentityNodes(ctx, project, id, want-have) }) {
			return
		}
		for want < have {
			d, err := r.client.GetIdentityCluster(ctx, project, id)
			if err != nil {
				addError(&resp.Diagnostics, "Cannot read the identity provider", err)
				return
			}
			nodes := append([]client.IdentityNode(nil), d.Nodes...)
			sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Name > nodes[j].Name })
			victim := ""
			for _, n := range nodes {
				if !n.Database && n.Status != "removing" {
					victim = n.ID
					break
				}
			}
			if victim == "" {
				resp.Diagnostics.AddError("Cannot remove a node", "Every node left holds the provider's data.")
				return
			}
			if !step("node count", func() error { return r.client.RemoveIdentityNode(ctx, project, id, victim) }) {
				return
			}
			have--
		}
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	if !r.refresh(ctx, project, &plan, &resp.Diagnostics) {
		addError(&resp.Diagnostics, "The identity provider is gone", fmt.Errorf("provider %s", id))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *identityResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state identityModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 30*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	if err := r.client.DeleteIdentityCluster(ctx, project, id); err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the identity provider", err)
		return
	}
	if err := waitManagedGone(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The identity provider was not deleted in time", err)
	}
}

type identityCredentialsDataSource struct{ dataBase }

type identityCredentialsModel struct {
	ProjectID  types.String `tfsdk:"project_id"`
	ProviderID types.String `tfsdk:"provider_id"`
	URL        types.String `tfsdk:"url"`
	Username   types.String `tfsdk:"username"`
	Password   types.String `tfsdk:"password"`
	Realm      types.String `tfsdk:"realm"`
	BindDN     types.String `tfsdk:"bind_dn"`
}

func (d *identityCredentialsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_identity_credentials"
}

func (d *identityCredentialsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "The administrator's credentials of a managed identity provider. Every read is written to its journal; " +
			"the password ends up in the Terraform state: protect it.",
		Attributes: map[string]dsschema.Attribute{
			"project_id":  dsschema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project (default — the provider's)."},
			"provider_id": dsschema.StringAttribute{Required: true, MarkdownDescription: "Id of the `piratetm_identity_provider`."},
			"url":         dsschema.StringAttribute{Computed: true, MarkdownDescription: "Administration console."},
			"username":    dsschema.StringAttribute{Computed: true, MarkdownDescription: "Administrator's user name."},
			"password":    dsschema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Administrator's password."},
			"realm":       dsschema.StringAttribute{Computed: true, MarkdownDescription: "Keycloak: the realm the administrator signs in to."},
			"bind_dn":     dsschema.StringAttribute{Computed: true, MarkdownDescription: "OpenLDAP: the administrator's bind DN."},
		},
	}
}

func (d *identityCredentialsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg identityCredentialsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := d.project(ctx, cfg.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	c, err := d.client.GetIdentityCredentials(ctx, project, cfg.ProviderID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the administrator's credentials", err)
		return
	}
	cfg.ProjectID, cfg.URL, cfg.Username = types.StringValue(project), types.StringValue(c.URL), types.StringValue(c.Username)
	cfg.Password, cfg.Realm, cfg.BindDN = types.StringValue(c.Password), types.StringValue(c.Realm), types.StringValue(c.BindDN)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// ---------------------------------------------------------------- CrowdSec

type crowdsecResource struct{ base }

type crowdsecModel struct {
	ID                   types.String   `tfsdk:"id"`
	ProjectID            types.String   `tfsdk:"project_id"`
	Name                 types.String   `tfsdk:"name"`
	TariffID             types.String   `tfsdk:"tariff_id"`
	Location             types.String   `tfsdk:"location"`
	Version              types.String   `tfsdk:"version"`
	CPUShare             types.Int64    `tfsdk:"cpu_share"`
	BanDuration          types.String   `tfsdk:"ban_duration"`
	MaxBanDuration       types.String   `tfsdk:"max_ban_duration"`
	Escalate             types.Bool     `tfsdk:"escalate"`
	Simulation           types.Bool     `tfsdk:"simulation"`
	CommunitySharing     types.Bool     `tfsdk:"community_sharing"`
	Collections          types.Set      `tfsdk:"collections"`
	AllowProjectMachines types.Bool     `tfsdk:"allow_project_machines"`
	Status               types.String   `tfsdk:"status"`
	LAPIURLs             types.List     `tfsdk:"lapi_urls"`
	CACert               types.String   `tfsdk:"ca_cert"`
	Timeouts             timeouts.Value `tfsdk:"timeouts"`
}

var (
	durationPattern = regexp.MustCompile(`^[0-9]+(s|m|h)$`)
	crowdsecVersion = regexp.MustCompile(`^v[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}(-rc[0-9]{1,2})?$`)
)

func (r *crowdsecResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_crowdsec_cluster"
}

func (r *crowdsecResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A managed CrowdSec Local API: it collects the attacks the project's machines see and bans their sources " +
			"on every protected machine. The ban policy, community sharing and hub collections change in place.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Cluster id (`csc-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name: 3–32 lowercase letters, digits and `-`, starting with a letter.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: replace,
			},
			"tariff_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "CrowdSec tariff (`service = \"crowdsec\"`). Changing it creates a new cluster.",
				PlanModifiers: replace,
			},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")},
			},
			"version": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "CrowdSec version such as `v1.7.4` (default — the latest stable). A newer one is applied in place.",
				Validators:    []validator.String{stringvalidator.RegexMatches(crowdsecVersion, "use v<major>.<minor>.<patch>")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share, 10–100 % (default 100).",
				Validators:    []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"ban_duration": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "How long a first ban lasts, e.g. `4h` (default).",
				Validators:    []validator.String{stringvalidator.RegexMatches(durationPattern, "use a duration such as 4h")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"max_ban_duration": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Longest ban when escalating, e.g. `168h` (default).",
				Validators:    []validator.String{stringvalidator.RegexMatches(durationPattern, "use a duration such as 168h")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"escalate": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Make repeated bans of the same source longer (default `true`).",
			},
			"simulation": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Only log the decisions, ban nothing.",
			},
			"community_sharing": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Share the attacks with the CrowdSec community and receive its block list (default `true`).",
			},
			"collections": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "Hub collections installed, e.g. `crowdsecurity/linux` (the default), `crowdsecurity/nginx`.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"allow_project_machines": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Let the project's machines enrol (default `true`).",
			},
			"status":    schema.StringAttribute{Computed: true, MarkdownDescription: "`provisioning`, `ready`, `degraded`, `offline`, `failed` or `deleting`."},
			"lapi_urls": schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Addresses of the Local API."},
			"ca_cert":   computedString("CA certificate of the Local API (PEM)."),
		},
	}
}

func (r *crowdsecResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("cluster")(ctx, req, resp)
}

func (m *crowdsecModel) fill(c client.CrowdSecCluster) {
	m.ID = types.StringValue(c.ID)
	m.Name = types.StringValue(c.Name)
	m.Version = types.StringValue(c.Version)
	m.Status = types.StringValue(c.Status)
	m.CACert = types.StringValue(c.CACert)
	m.LAPIURLs = stringList(c.LAPIURLs)
	m.TariffID = keepIfNull(m.TariffID, idOrNull(c.Tariff))
	m.Location = keepIfNull(m.Location, locationOrNull(c.Location))
	p := c.Spec.Profiles
	if p.BanDuration != "" {
		m.BanDuration = types.StringValue(p.BanDuration)
	}
	if p.MaxDuration != "" {
		m.MaxBanDuration = types.StringValue(p.MaxDuration)
	}
	m.Escalate, m.Simulation = types.BoolValue(p.Escalate), types.BoolValue(p.Simulation)
	m.CommunitySharing = types.BoolValue(c.Spec.Community.Enabled)
	m.AllowProjectMachines = types.BoolValue(c.Spec.Options.AllowProjectMachines)
	m.Collections = stringSet(c.Spec.Hub.Collections)
	for _, s := range []*types.String{&m.BanDuration, &m.MaxBanDuration} {
		if s.IsUnknown() {
			*s = types.StringNull()
		}
	}
}

func (r *crowdsecResource) reader(project, id string) func(context.Context) (managedState, error) {
	return func(ctx context.Context) (managedState, error) {
		d, err := r.client.GetCrowdSecCluster(ctx, project, id)
		if err != nil {
			return managedState{}, err
		}
		return managedState{status: d.Cluster.Status, message: d.Cluster.StatusMessage, op: d.Operation}, nil
	}
}

func (r *crowdsecResource) refresh(ctx context.Context, project string, m *crowdsecModel, diags *diag.Diagnostics) bool {
	d, err := r.client.GetCrowdSecCluster(ctx, project, m.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		addError(diags, "Cannot read the CrowdSec cluster", err)
		return true
	}
	m.fill(d.Cluster)
	if share, err := r.client.GetManagedCPUShare(ctx, project, "crowdsec", m.ID.ValueString(), ""); err == nil && share.CPUShare > 0 {
		m.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if m.CPUShare.IsUnknown() || m.CPUShare.IsNull() {
		m.CPUShare = types.Int64Value(100)
	}
	return true
}

// applySettings applies the policy, community, hub and switches that differ
// from prior (nil prior — everything configured).
func (r *crowdsecResource) applySettings(ctx context.Context, project, id string, plan crowdsecModel, prior *crowdsecModel, diags *diag.Diagnostics) {
	read := r.reader(project, id)
	profiles := map[string]any{}
	if !plan.BanDuration.IsUnknown() && !plan.BanDuration.IsNull() && (prior == nil || !plan.BanDuration.Equal(prior.BanDuration)) {
		profiles["ban_duration"] = plan.BanDuration.ValueString()
	}
	if !plan.MaxBanDuration.IsUnknown() && !plan.MaxBanDuration.IsNull() && (prior == nil || !plan.MaxBanDuration.Equal(prior.MaxBanDuration)) {
		profiles["max_duration"] = plan.MaxBanDuration.ValueString()
	}
	if prior == nil || !plan.Escalate.Equal(prior.Escalate) {
		profiles["escalate"] = plan.Escalate.ValueBool()
	}
	if prior == nil || !plan.Simulation.Equal(prior.Simulation) {
		profiles["simulation"] = plan.Simulation.ValueBool()
	}
	settings := map[string]any{}
	if len(profiles) > 0 {
		settings["profiles"] = profiles
	}
	if prior == nil || !plan.CommunitySharing.Equal(prior.CommunitySharing) {
		settings["community"] = map[string]any{"enabled": plan.CommunitySharing.ValueBool()}
	}
	if len(settings) > 0 {
		if err := r.client.SetCrowdSecSettings(ctx, project, id, settings); err != nil {
			addError(diags, "Cannot change the ban policy of the CrowdSec cluster", err)
			return
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(diags, "The ban policy change did not finish", err)
			return
		}
	}
	if !plan.Collections.IsUnknown() && !plan.Collections.IsNull() && (prior == nil || !plan.Collections.Equal(prior.Collections)) {
		if err := r.client.SetCrowdSecHub(ctx, project, id, map[string]any{"collections": listStrings(ctx, plan.Collections, diags),
			"auto_update": true}); err != nil {
			addError(diags, "Cannot change the hub collections of the CrowdSec cluster", err)
			return
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(diags, "The hub change did not finish", err)
			return
		}
	}
	if prior == nil && !plan.AllowProjectMachines.ValueBool() || prior != nil && !plan.AllowProjectMachines.Equal(prior.AllowProjectMachines) {
		if err := r.client.SetCrowdSecSwitches(ctx, project, id, map[string]any{"allow_project_machines": plan.AllowProjectMachines.ValueBool()}); err != nil {
			addError(diags, "Cannot change the CrowdSec cluster", err)
		}
	}
}

func (r *crowdsecResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan crowdsecModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 40*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	body := map[string]any{"tariff_id": plan.TariffID.ValueString(), "name": plan.Name.ValueString()}
	putString(body, "location", plan.Location)
	putString(body, "version", plan.Version)
	putInt(body, "cpu_share", plan.CPUShare)
	raw, err := r.client.OrderManaged(ctx, project, "crowdsec", body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the CrowdSec cluster", err)
		return
	}
	var created client.CrowdSecDetail
	if err := json.Unmarshal(raw, &created); err != nil || created.Cluster.ID == "" {
		addError(&resp.Diagnostics, "Cannot create the CrowdSec cluster", fmt.Errorf("the answer names no cluster: %v", err))
		return
	}
	id := created.Cluster.ID
	configured := plan
	plan.ProjectID = types.StringValue(project)
	plan.fill(created.Cluster)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = types.Int64Value(100)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if err := waitManagedUp(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The CrowdSec cluster did not become ready", err)
		return
	}
	// The order cannot carry the policy: it is applied once the cluster runs.
	r.applySettings(ctx, project, id, configured, nil, &resp.Diagnostics)
	r.refresh(ctx, project, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *crowdsecResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state crowdsecModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	if !r.refresh(ctx, project, &state, &resp.Diagnostics) || state.Status.ValueString() == "deleting" {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *crowdsecResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state crowdsecModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 40*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	read := r.reader(project, id)
	if !plan.Version.IsUnknown() && !plan.Version.IsNull() && !plan.Version.Equal(state.Version) {
		if err := r.client.UpgradeCrowdSecCluster(ctx, project, id, plan.Version.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot upgrade the CrowdSec cluster", err)
			return
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The upgrade did not finish", err)
			return
		}
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) {
		if err := r.client.SetManagedCPUShare(ctx, project, "crowdsec", id, "", int(plan.CPUShare.ValueInt64())); err != nil {
			addError(&resp.Diagnostics, "Cannot change the CPU share of the CrowdSec cluster", err)
			return
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The CPU share change did not finish", err)
			return
		}
	}
	r.applySettings(ctx, project, id, plan, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	if !r.refresh(ctx, project, &plan, &resp.Diagnostics) {
		addError(&resp.Diagnostics, "The CrowdSec cluster is gone", fmt.Errorf("cluster %s", id))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *crowdsecResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state crowdsecModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 30*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	if err := r.client.DeleteCrowdSecCluster(ctx, project, id); err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the CrowdSec cluster", err)
		return
	}
	if err := waitManagedGone(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The CrowdSec cluster was not deleted in time", err)
	}
}
