package provider

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerDataSource(func() datasource.DataSource { return &projectDataSource{} })
	registerDataSource(func() datasource.DataSource { return &networksDataSource{} })
	registerDataSource(func() datasource.DataSource { return &vpsDataSource{} })
}

// ---------------------------------------------------------------- project

type projectDataSource struct{ dataBase }

type projectDataModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Status      types.String `tfsdk:"status"`
	Currency    types.String `tfsdk:"currency"`
	Default     types.Bool   `tfsdk:"default"`
	Own         types.Bool   `tfsdk:"own"`
	Role        types.String `tfsdk:"role"`
	CreatedAt   types.String `tfsdk:"created_at"`
}

func (d *projectDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (d *projectDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A cloud project of the account (or a team project it was invited to), found by id or name; " +
			"with neither, the project the provider works in (its `project_id`, else the account's default project).",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project id."},
			"name":        schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project name (case-insensitive)."},
			"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
			"status":      schema.StringAttribute{Computed: true, MarkdownDescription: "Status."},
			"currency":    schema.StringAttribute{Computed: true, MarkdownDescription: "Billing currency."},
			"default":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it is the account's default project."},
			"own":         schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the account owns it (false — a team project)."},
			"role":        schema.StringAttribute{Computed: true, MarkdownDescription: "The account's role in a team project."},
			"created_at":  schema.StringAttribute{Computed: true, MarkdownDescription: "Creation time."},
		},
	}
}

func (d *projectDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg projectDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, name := cfg.ID.ValueString(), cfg.Name.ValueString()
	if id == "" && name == "" {
		var err error
		if id, err = d.client.DefaultProject(ctx); err != nil {
			addError(&resp.Diagnostics, "Cannot resolve the project", err)
			return
		}
	}
	items, err := d.client.ListProjects(ctx)
	if err != nil {
		// An API without the projects list still answers the current project.
		if client.IsNotFound(err) && id != "" {
			p, err := d.client.CurrentProject(ctx, id)
			if err != nil {
				addError(&resp.Diagnostics, "Cannot read the project", err)
				return
			}
			cfg.ID, cfg.Name, cfg.Description = types.StringValue(p.ID), types.StringValue(p.Name), types.StringValue(p.Description)
			cfg.Status, cfg.Currency = types.StringValue(p.Status), types.StringValue(p.Currency)
			cfg.Default, cfg.Own, cfg.Role, cfg.CreatedAt = types.BoolValue(true), types.BoolValue(true), types.StringValue(""), types.StringValue("")
			resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
			return
		}
		addError(&resp.Diagnostics, "Cannot list the projects", err)
		return
	}
	for _, p := range items {
		if id != "" && p.ID != id || name != "" && !strings.EqualFold(p.Name, name) {
			continue
		}
		cfg.ID, cfg.Name, cfg.Description = types.StringValue(p.ID), types.StringValue(p.Name), types.StringValue(p.Description)
		cfg.Status, cfg.Currency, cfg.Default = types.StringValue(p.Status), types.StringValue(p.Currency), types.BoolValue(p.Default)
		cfg.Own, cfg.Role = types.BoolValue(p.Own), types.StringValue(p.Role)
		cfg.CreatedAt = types.StringValue("")
		if !p.CreatedAt.IsZero() {
			cfg.CreatedAt = types.StringValue(p.CreatedAt.UTC().Format(time.RFC3339))
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
		return
	}
	resp.Diagnostics.AddError("No such project", "No project of the account matches.")
}

// ---------------------------------------------------------------- networks

var networkAttrTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "default": types.BoolType, "location": types.StringType,
	"cidr": types.StringType, "status": types.StringType, "servers": types.Int64Type,
}

type networksDataSource struct{ dataBase }

type networksModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	Location  types.String `tfsdk:"location"`
	Networks  types.List   `tfsdk:"networks"`
}

func (d *networksDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_networks"
}

func (d *networksDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The private networks of a project: its own network of each location (`default = true`) and the ones made with `piratetm_network`.",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project (default — the provider's)."},
			"location":   schema.StringAttribute{Optional: true, MarkdownDescription: "Only the networks of this location."},
			"networks": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The networks.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":       schema.StringAttribute{Computed: true, MarkdownDescription: "Network id (`network_id` of a server)."},
					"name":     schema.StringAttribute{Computed: true, MarkdownDescription: "Name."},
					"default":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it is the project's own network of the location."},
					"location": schema.StringAttribute{Computed: true, MarkdownDescription: "Location id."},
					"cidr":     schema.StringAttribute{Computed: true, MarkdownDescription: "Address block."},
					"status":   schema.StringAttribute{Computed: true, MarkdownDescription: "Status."},
					"servers":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Servers on the network."},
				}},
			},
		},
	}
}

func (d *networksDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg networksModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := d.project(ctx, cfg.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	items, err := d.client.ListNetworks(ctx, project)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the networks", err)
		return
	}
	out := []attr.Value{}
	for _, n := range items {
		for _, loc := range networkLocations(n) {
			if l := cfg.Location.ValueString(); l != "" && l != loc {
				continue
			}
			out = append(out, types.ObjectValueMust(networkAttrTypes, map[string]attr.Value{
				"id": types.StringValue(n.ID), "name": types.StringValue(n.Title), "default": types.BoolValue(n.Default),
				"location": types.StringValue(loc), "cidr": types.StringValue(n.CIDR), "status": types.StringValue(n.Status),
				"servers": types.Int64Value(int64(n.Servers)),
			}))
		}
	}
	cfg.ProjectID = types.StringValue(project)
	cfg.Networks = types.ListValueMust(types.ObjectType{AttrTypes: networkAttrTypes}, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

func networkLocations(n client.Network) []string {
	if len(n.Locations) == 0 {
		return []string{""}
	}
	out := make([]string, 0, len(n.Locations))
	for _, l := range n.Locations {
		out = append(out, l.ID)
	}
	return out
}

// ---------------------------------------------------------------- vps

type vpsDataSource struct{ dataBase }

type vpsDataModel struct {
	ProjectID   types.String `tfsdk:"project_id"`
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Status      types.String `tfsdk:"status"`
	IPv4Address types.String `tfsdk:"ipv4_address"`
	PublicIPv4  types.List   `tfsdk:"public_ipv4"`
	PrivateIPv4 types.String `tfsdk:"private_ipv4"`
	IPv6Address types.String `tfsdk:"ipv6_address"`
	OSName      types.String `tfsdk:"os_name"`
	CPU         types.Int64  `tfsdk:"cpu"`
	RAMMB       types.Int64  `tfsdk:"ram_mb"`
	DiskGB      types.Int64  `tfsdk:"disk_gb"`
}

func (d *vpsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vps"
}

func (d *vpsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A server of a project, found by id or by exact name — for servers managed elsewhere.",
		Attributes: map[string]schema.Attribute{
			"project_id":   schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project (default — the provider's)."},
			"id":           schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Server id."},
			"name":         schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Exact server name."},
			"status":       schema.StringAttribute{Computed: true, MarkdownDescription: "Status."},
			"ipv4_address": schema.StringAttribute{Computed: true, MarkdownDescription: "First public IPv4 address."},
			"public_ipv4":  schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Every public IPv4 address."},
			"private_ipv4": schema.StringAttribute{Computed: true, MarkdownDescription: "Private address."},
			"ipv6_address": schema.StringAttribute{Computed: true, MarkdownDescription: "IPv6 address."},
			"os_name":      schema.StringAttribute{Computed: true, MarkdownDescription: "Operating system."},
			"cpu":          schema.Int64Attribute{Computed: true, MarkdownDescription: "vCPUs."},
			"ram_mb":       schema.Int64Attribute{Computed: true, MarkdownDescription: "Memory, MB."},
			"disk_gb":      schema.Int64Attribute{Computed: true, MarkdownDescription: "System disk, GB."},
		},
	}
}

func (d *vpsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg vpsDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := d.project(ctx, cfg.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	var v client.VPS
	switch {
	case cfg.ID.ValueString() != "":
		if v, err = d.client.GetVPS(ctx, project, cfg.ID.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot read the server", err)
			return
		}
	case cfg.Name.ValueString() != "":
		servers, err := d.client.ListVPS(ctx, project)
		if err != nil {
			addError(&resp.Diagnostics, "Cannot list the servers", err)
			return
		}
		matches := 0
		for _, s := range servers {
			if s.Name == cfg.Name.ValueString() {
				v, matches = s, matches+1
			}
		}
		if matches != 1 {
			resp.Diagnostics.AddError("Server not found", "No single server of the project has this name (found "+strconv.Itoa(matches)+").")
			return
		}
	default:
		resp.Diagnostics.AddError("Nothing to search by", "Set id or name.")
		return
	}
	public, err := d.client.ServerPublicIPv4(ctx, project, v)
	if client.IsNotFound(err) {
		public, err = v.PublicIPv4(), nil
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the addresses of the server", err)
		return
	}
	cfg.ProjectID, cfg.ID, cfg.Name = types.StringValue(project), types.StringValue(v.ID.String()), types.StringValue(v.Name)
	cfg.Status, cfg.PublicIPv4 = types.StringValue(v.Status), stringList(public)
	cfg.IPv4Address = types.StringValue("")
	if len(public) > 0 {
		cfg.IPv4Address = types.StringValue(public[0])
	}
	cfg.PrivateIPv4, cfg.IPv6Address, cfg.OSName = types.StringValue(v.PrivateIPv4()), types.StringValue(v.IPv6), types.StringValue(v.OSName)
	cfg.CPU, cfg.RAMMB, cfg.DiskGB = types.Int64Value(int64(v.CPU)), types.Int64Value(int64(v.RAM)), types.Int64Value(int64(v.Storage))
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
