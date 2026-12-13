package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerResource(func() resource.Resource { return &dnsAccountResource{} })
	registerResource(func() resource.Resource { return &dnsZoneResource{} })
	registerResource(func() resource.Resource { return &dnsRecordResource{} })
	registerDataSource(func() datasource.DataSource { return &dnsZoneDataSource{} })
}

// ---------------------------------------------------------------- account (Cloudflare)

type dnsAccountResource struct{ base }

type dnsAccountModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Name      types.String `tfsdk:"name"`
	APIToken  types.String `tfsdk:"api_token"`
	Status    types.String `tfsdk:"status"`
	Zones     types.Int64  `tfsdk:"zones"`
}

func (r *dnsAccountResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_account"
}

func (r *dnsAccountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Connects your own Cloudflare account to a project: its zones appear in the project " +
			"(`piratetm_dns_zone` data source) and their records can be managed with `piratetm_dns_record`.\n\n" +
			"The token needs the Zone:Read and DNS:Edit permissions. It stays with the platform and is never read back. " +
			"Disconnecting removes the zones from the project; Cloudflare keeps them.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Account id (numeric)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("Cloudflare"),
				MarkdownDescription: "Display name (default `Cloudflare`).",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 64)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"api_token": schema.StringAttribute{
				Required: true, Sensitive: true,
				MarkdownDescription: "Cloudflare API token. A new token replaces the connection.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "`verified`, `pending` or `failed`."},
			"zones":  schema.Int64Attribute{Computed: true, MarkdownDescription: "How many zones the account brought."},
		},
	}
}

func (r *dnsAccountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <account id> or <project id>/<account id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (r *dnsAccountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	a, err := r.client.ConnectDNSAccount(ctx, project, plan.Name.ValueString(), plan.APIToken.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot connect the DNS account", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.ID, plan.Status, plan.Zones = types.StringValue(a.ID.String()), types.StringValue(a.Status), types.Int64Value(int64(a.Zones))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsAccountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dnsAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	accounts, err := r.client.ListDNSAccounts(ctx, project)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the DNS accounts", err)
		return
	}
	for _, a := range accounts {
		if a.ID.String() == state.ID.ValueString() {
			state.ProjectID = types.StringValue(project)
			state.Name, state.Status, state.Zones = types.StringValue(a.Name), types.StringValue(a.Status), types.Int64Value(int64(a.Zones))
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *dnsAccountResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan dnsAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsAccountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dnsAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DisconnectDNSAccount(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot disconnect the DNS account", err)
	}
}

// ---------------------------------------------------------------- zone (platform DNS)

type dnsZoneResource struct{ base }

type dnsZoneModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	AccountID   types.String `tfsdk:"account_id"`
	Name        types.String `tfsdk:"name"`
	Kind        types.String `tfsdk:"kind"`
	Nameservers types.List   `tfsdk:"nameservers"`
	DNSSEC      types.Bool   `tfsdk:"dnssec"`
	Provider    types.String `tfsdk:"provider_name"`
}

func (r *dnsZoneResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_zone"
}

func (r *dnsZoneResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS zone hosted on the platform DNS servers. Point the domain's delegation at the name servers the platform names.\n\n" +
			"Zones of a connected Cloudflare account are not created here: look them up with the `piratetm_dns_zone` data source. " +
			"Deleting the resource deletes the zone with every record in it.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Zone id (numeric)."),
			"project_id": projectAttribute(),
			"account_id": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Platform DNS account of the project the zone is made on; left out — the only one the project has.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIfConfigured()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Domain name, e.g. `example.com`.",
				Validators:    []validator.String{stringvalidator.RegexMatches(domainPattern, "must be a domain name")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"kind": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("Native"),
				MarkdownDescription: "`Native` (default) or `Master`.",
				Validators:          []validator.String{stringvalidator.OneOf("Native", "Master")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"nameservers": schema.ListAttribute{
				ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "Name servers of the zone (its NS records). Left out — the platform's own, when it names them.",
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown(), listplanmodifier.RequiresReplaceIfConfigured()},
			},
			"dnssec": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Sign the zone with DNSSEC. Changed in place.",
			},
			"provider_name": schema.StringAttribute{Computed: true, MarkdownDescription: "DNS provider of the zone (`pdns`)."},
		},
	}
}

func (r *dnsZoneResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <zone id> or <project id>/<zone id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (r *dnsZoneResource) findZone(ctx context.Context, project, id string) (client.DNSZone, error) {
	zones, err := r.client.ListDNSZones(ctx, project)
	if err != nil {
		return client.DNSZone{}, err
	}
	for _, z := range zones {
		if z.ID.String() == id {
			return z, nil
		}
	}
	return client.DNSZone{}, &client.Error{StatusCode: 404, Code: "resource_not_found", Message: "no such DNS zone"}
}

func (r *dnsZoneResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsZoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	account := plan.AccountID.ValueString()
	if account == "" {
		accounts, err := r.client.ListCloudAccounts(ctx, project)
		if err != nil {
			addError(&resp.Diagnostics, "Cannot list the accounts of the project", err)
			return
		}
		var found []string
		for _, a := range accounts {
			if a.Provider == "pdns" || a.Provider == "powerdns" {
				found = append(found, a.ID.String())
			}
		}
		if len(found) != 1 {
			resp.Diagnostics.AddAttributeError(path.Root("account_id"), "Cannot pick the DNS account",
				fmt.Sprintf("The project has %d platform DNS accounts: name one with account_id. "+
					"Without any, connect your Cloudflare account (piratetm_dns_account) instead.", len(found)))
			return
		}
		account = found[0]
	}
	in := client.DNSZoneInput{Name: strings.TrimSuffix(strings.ToLower(plan.Name.ValueString()), "."), Kind: plan.Kind.ValueString(),
		Nameservers: listStrings(ctx, plan.Nameservers, &resp.Diagnostics), DNSSEC: plan.DNSSEC.ValueBool()}
	z, err := r.client.CreateDNSZone(ctx, project, account, in)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the DNS zone", err)
		return
	}
	plan.ProjectID, plan.AccountID = types.StringValue(project), types.StringValue(account)
	plan.ID, plan.Provider = types.StringValue(z.ID.String()), types.StringValue(z.Provider)
	r.readSettings(ctx, project, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// readSettings fills what the zone reports about itself (best effort).
func (r *dnsZoneResource) readSettings(ctx context.Context, project string, m *dnsZoneModel) {
	st, err := r.client.GetDNSZoneSettings(ctx, project, m.ID.ValueString())
	if err == nil {
		m.DNSSEC = types.BoolValue(st.Zone.DNSSEC)
		if m.Nameservers.IsUnknown() || m.Nameservers.IsNull() {
			ns := make([]string, 0, len(st.Zone.Nameservers))
			for _, n := range st.Zone.Nameservers {
				ns = append(ns, strings.TrimSuffix(n, "."))
			}
			m.Nameservers = stringList(ns)
		}
	}
	if m.Nameservers.IsUnknown() {
		m.Nameservers = stringList(nil)
	}
}

func (r *dnsZoneResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dnsZoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	z, err := r.findZone(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the DNS zone", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.Name, state.Provider = types.StringValue(z.Name), types.StringValue(z.Provider)
	r.readSettings(ctx, project, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *dnsZoneResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state dnsZoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.DNSSEC.Equal(state.DNSSEC) {
		if err := r.client.SetDNSZoneDNSSEC(ctx, state.ProjectID.ValueString(), state.ID.ValueString(), plan.DNSSEC.ValueBool()); err != nil {
			addError(&resp.Diagnostics, "Cannot change DNSSEC of the zone", err)
			return
		}
	}
	plan.ID, plan.ProjectID, plan.AccountID, plan.Provider = state.ID, state.ProjectID, state.AccountID, state.Provider
	r.readSettings(ctx, state.ProjectID.ValueString(), &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsZoneResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dnsZoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteDNSZone(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the DNS zone", err)
	}
}

// ---------------------------------------------------------------- record

type dnsRecordResource struct{ base }

type dnsRecordModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	ZoneID    types.String `tfsdk:"zone_id"`
	Name      types.String `tfsdk:"name"`
	Type      types.String `tfsdk:"type"`
	Values    types.Set    `tfsdk:"values"`
	TTL       types.Int64  `tfsdk:"ttl"`
	Proxied   types.Bool   `tfsdk:"proxied"`
	FQDN      types.String `tfsdk:"fqdn"`
}

var recordTypes = []string{"A", "AAAA", "ALIAS", "CAA", "CNAME", "DS", "HTTPS", "LOC", "MX", "NAPTR", "NS", "PTR", "SPF", "SRV",
	"SSHFP", "SVCB", "TLSA", "TXT", "URI"}

func (r *dnsRecordResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_record"
}

func (r *dnsRecordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS record set: every value of one name and type in a zone (a platform DNS zone or one of a connected Cloudflare account).\n\n" +
			"One resource per (zone, name, type): two resources for the same name and type would overwrite each other. " +
			"Priorities go into the values: `\"10 mail.example.com\"` for MX, `\"10 5 443 sip.example.com\"` for SRV.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Record id (numeric)."),
			"project_id": projectAttribute(),
			"zone_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Zone id (`piratetm_dns_zone` resource or data source).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name in the zone: `www`, `@` for the apex, or a full name inside the zone.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				Required: true, MarkdownDescription: "Record type: " + strings.Join(recordTypes, ", ") + ".",
				Validators:    []validator.String{stringvalidator.OneOf(recordTypes...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"values": schema.SetAttribute{
				ElementType: types.StringType, Required: true, MarkdownDescription: "Values of the record set (CNAME and ALIAS take one).",
				Validators: []validator.Set{setvalidator.SizeAtLeast(1)},
			},
			"ttl": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(300),
				MarkdownDescription: "Time to live in seconds (default 300).",
				Validators:          []validator.Int64{int64validator.Between(1, 604800)},
			},
			"proxied": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Proxy through Cloudflare (Cloudflare zones, A, AAAA and CNAME only).",
			},
			"fqdn": schema.StringAttribute{Computed: true, MarkdownDescription: "Full name of the record."},
		},
	}
}

func (r *dnsRecordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg dnsRecordModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Values.IsUnknown() || cfg.Type.IsUnknown() {
		return
	}
	t := cfg.Type.ValueString()
	if (t == "CNAME" || t == "ALIAS") && len(cfg.Values.Elements()) > 1 {
		resp.Diagnostics.AddAttributeError(path.Root("values"), "Too many values", "A "+t+" record takes exactly one value.")
	}
	if cfg.Proxied.ValueBool() && t != "A" && t != "AAAA" && t != "CNAME" {
		resp.Diagnostics.AddAttributeError(path.Root("proxied"), "Cannot proxy this record", "Only A, AAAA and CNAME records are proxied.")
	}
}

func (r *dnsRecordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <zone id>/<record id> or <project id>/<zone id>/<record id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("zone_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

// normalizeRecordValue is a value as providers return it: no trailing dot,
// no surrounding quotes.
func normalizeRecordValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) {
		v = v[1 : len(v)-1]
	}
	return strings.ToLower(strings.TrimSuffix(v, "."))
}

func sameValues(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	na, nb := make([]string, len(a)), make([]string, len(b))
	for i := range a {
		na[i], nb[i] = normalizeRecordValue(a[i]), normalizeRecordValue(b[i])
	}
	sort.Strings(na)
	sort.Strings(nb)
	for i := range na {
		if na[i] != nb[i] {
			return false
		}
	}
	return true
}

func (r *dnsRecordResource) find(ctx context.Context, project, zone, id, fqdn, typ string) (client.DNSRecord, error) {
	records, err := r.client.ListDNSRecords(ctx, project, zone)
	if err != nil {
		return client.DNSRecord{}, err
	}
	for _, rec := range records {
		if rec.ID.String() == id {
			return rec, nil
		}
	}
	// A record set the provider rewrote under a new row keeps its name and type.
	for _, rec := range records {
		if fqdn != "" && strings.EqualFold(strings.TrimSuffix(rec.FQDN, "."), fqdn) && strings.EqualFold(rec.Type, typ) {
			return rec, nil
		}
	}
	return client.DNSRecord{}, &client.Error{StatusCode: 404, Code: "resource_not_found", Message: "no such DNS record"}
}

func (m *dnsRecordModel) fill(ctx context.Context, rec client.DNSRecord) {
	m.ID = types.StringValue(rec.ID.String())
	configured := listStrings(ctx, m.Values, nil)
	if !sameValues(configured, rec.Values) {
		m.Values = stringSet(rec.Values)
	}
	if rec.TTL > 1 {
		m.TTL = types.Int64Value(int64(rec.TTL))
	}
	m.Proxied = types.BoolValue(rec.Proxied)
	fqdn := rec.FQDN
	if fqdn == "" {
		fqdn = rec.Name
	}
	m.FQDN = types.StringValue(strings.TrimSuffix(fqdn, "."))
}

func (r *dnsRecordResource) zoneName(ctx context.Context, project, zone string) string {
	zones, err := r.client.ListDNSZones(ctx, project)
	if err != nil {
		return ""
	}
	for _, z := range zones {
		if z.ID.String() == zone {
			return z.Name
		}
	}
	return ""
}

func (r *dnsRecordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	zone := plan.ZoneID.ValueString()
	in := client.DNSRecordInput{Name: plan.Name.ValueString(), Type: plan.Type.ValueString(),
		Values: listStrings(ctx, plan.Values, &resp.Diagnostics), TTL: int(plan.TTL.ValueInt64()), Proxied: plan.Proxied.ValueBool()}
	rec, err := r.client.CreateDNSRecord(ctx, project, zone, in)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the DNS record", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(ctx, rec)
	if plan.FQDN.ValueString() == "" {
		plan.FQDN = types.StringValue(client.FQDN(plan.Name.ValueString(), r.zoneName(ctx, project, zone)))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsRecordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	rec, err := r.find(ctx, project, state.ZoneID.ValueString(), state.ID.ValueString(), state.FQDN.ValueString(), state.Type.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the DNS record", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	if state.Type.IsNull() {
		state.Type = types.StringValue(strings.ToUpper(rec.Type))
	}
	if state.Name.IsNull() {
		state.Name = types.StringValue(strings.TrimSuffix(rec.FQDN, "."))
	}
	state.fill(ctx, rec)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *dnsRecordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, zone, id := state.ProjectID.ValueString(), state.ZoneID.ValueString(), state.ID.ValueString()
	in := client.DNSRecordInput{Values: listStrings(ctx, plan.Values, &resp.Diagnostics), TTL: int(plan.TTL.ValueInt64()),
		Proxied: plan.Proxied.ValueBool()}
	if err := r.client.UpdateDNSRecord(ctx, project, id, in); err != nil {
		addError(&resp.Diagnostics, "Cannot change the DNS record", err)
		return
	}
	rec, err := r.find(ctx, project, zone, id, state.FQDN.ValueString(), state.Type.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the DNS record", err)
		return
	}
	plan.ProjectID = state.ProjectID
	plan.fill(ctx, rec)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsRecordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, zone, id := state.ProjectID.ValueString(), state.ZoneID.ValueString(), state.ID.ValueString()
	err := r.client.DeleteDNSRecord(ctx, project, id)
	if client.IsNotFound(err) {
		// The DNS service answers "not found" for its own failures too: make sure.
		if _, ferr := r.find(ctx, project, zone, id, "", ""); client.IsNotFound(ferr) {
			return
		}
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot delete the DNS record", err)
	}
}

// ---------------------------------------------------------------- zone data source

type dnsZoneDataSource struct{ dataBase }

type dnsZoneDataModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Provider  types.String `tfsdk:"provider_name"`
}

func (d *dnsZoneDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_zone"
}

func (d *dnsZoneDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "A DNS zone of the project, found by name: a platform DNS zone or one of a connected Cloudflare account.",
		Attributes: map[string]dsschema.Attribute{
			"project_id":    dsschema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project (default — the provider's)."},
			"name":          dsschema.StringAttribute{Required: true, MarkdownDescription: "Domain name."},
			"id":            dsschema.StringAttribute{Computed: true, MarkdownDescription: "Zone id: pass it as `zone_id`."},
			"provider_name": dsschema.StringAttribute{Computed: true, MarkdownDescription: "`pdns` (platform DNS) or `cloudflare`."},
		},
	}
}

func (d *dnsZoneDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg dnsZoneDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := d.project(ctx, cfg.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	zones, err := d.client.ListDNSZones(ctx, project)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the DNS zones", err)
		return
	}
	want := strings.TrimSuffix(strings.ToLower(cfg.Name.ValueString()), ".")
	for _, z := range zones {
		if strings.TrimSuffix(strings.ToLower(z.Name), ".") == want {
			cfg.ProjectID, cfg.ID, cfg.Provider = types.StringValue(project), types.StringValue(z.ID.String()), types.StringValue(z.Provider)
			resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
			return
		}
	}
	resp.Diagnostics.AddError("No such DNS zone", "The project has no zone "+want+". Connect its Cloudflare account or create it with piratetm_dns_zone.")
}
