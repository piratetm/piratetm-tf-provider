package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerResource(func() resource.Resource { return &vpnServerResource{} })
	registerResource(func() resource.Resource { return &vpnClientResource{} })
	registerResource(func() resource.Resource { return &bucketResource{} })
	registerResource(func() resource.Resource { return &bucketKeyResource{} })
	registerDataSource(func() datasource.DataSource { return &storagesDataSource{} })
}

// ---------------------------------------------------------------- VPN server

type vpnServerResource struct{ base }

type vpnServerModel struct {
	ID              types.String   `tfsdk:"id"`
	ProjectID       types.String   `tfsdk:"project_id"`
	Name            types.String   `tfsdk:"name"`
	TariffID        types.String   `tfsdk:"tariff_id"`
	Location        types.String   `tfsdk:"location"`
	NetworkID       types.String   `tfsdk:"network_id"`
	Protocol        types.String   `tfsdk:"protocol"`
	PoolCIDR        types.String   `tfsdk:"pool_cidr"`
	DNSServers      types.List     `tfsdk:"dns_servers"`
	PublicIPCountry types.String   `tfsdk:"public_ip_country"`
	Hubs            types.Int64    `tfsdk:"hubs"`
	CPUShare        types.Int64    `tfsdk:"cpu_share"`
	Status          types.String   `tfsdk:"status"`
	Endpoint        types.String   `tfsdk:"endpoint"`
	PublicIP        types.String   `tfsdk:"public_ip"`
	Port            types.Int64    `tfsdk:"port"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

func (r *vpnServerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vpn_server"
}

func (r *vpnServerResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new VPN server.", "Changing it creates a new VPN server.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true})},
		MarkdownDescription: "A managed VPN server (WireGuard, AmneziaWG or OpenVPN) into the project's private network: one or more hubs, " +
			"each with its own public address (more hubs — failover). Devices connect with `piratetm_vpn_client` configurations.\n\n" +
			"In place: `dns_servers`, `hubs` and `cpu_share`.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("VPN server id."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name: 3–32 lowercase letters, digits and `-`, unique in the project.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: replace,
			},
			"tariff_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "VPN tariff (`service = \"vpn\"`). Changing it creates a new server.", PlanModifiers: replace,
			},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new VPN server.", "Changing it creates a new VPN server.")},
			},
			"network_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Network clients reach (default — the project network of the location).", PlanModifiers: replace,
			},
			"protocol": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("wireguard"),
				MarkdownDescription: "`wireguard` (default), `amneziawg` (obfuscated WireGuard) or `openvpn`.",
				Validators:          []validator.String{stringvalidator.OneOf("wireguard", "amneziawg", "openvpn")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"pool_cidr": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Addresses of the clients, a private /20–/28 (default — the next free /24 of 10.8.0.0/13).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new VPN server.", "Changing it creates a new VPN server.")},
			},
			"dns_servers": schema.ListAttribute{
				ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "DNS servers clients get (at most 3). Changed in place; existing device configurations keep the old ones.",
				Validators:          []validator.List{listvalidator.SizeAtMost(3)},
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"public_ip_country": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Country of the hubs' addresses (default — the location's).",
				Validators:    []validator.String{stringvalidator.RegexMatches(countryCode, "must be a two-letter country code")},
				PlanModifiers: replace,
			},
			"hubs": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Hubs, 1–8 (default — the tariff's; OpenVPN has one). Changed in place.",
				Validators:    []validator.Int64{int64validator.Between(1, 8)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share of the hubs, 10–100 % (default 100).",
				Validators:    []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"status":    schema.StringAttribute{Computed: true, MarkdownDescription: "`provisioning`, `addressing`, `ready`, `degraded`, `offline` or `failed`."},
			"endpoint":  schema.StringAttribute{Computed: true, MarkdownDescription: "`address:port` devices connect to."},
			"public_ip": schema.StringAttribute{Computed: true, MarkdownDescription: "Public address of the active hub."},
			"port":      schema.Int64Attribute{Computed: true, MarkdownDescription: "Port devices connect to."},
		},
	}
}

func (r *vpnServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("server")(ctx, req, resp)
}

func (m *vpnServerModel) fill(v client.VPNServer) {
	m.ID = types.StringValue(v.ID.String())
	m.Name = types.StringValue(v.Name)
	if v.Protocol != "" {
		m.Protocol = types.StringValue(v.Protocol)
	}
	if v.PoolCIDR != "" {
		m.PoolCIDR = types.StringValue(v.PoolCIDR)
	} else if m.PoolCIDR.IsUnknown() {
		m.PoolCIDR = types.StringNull()
	}
	if v.DNSServers != nil || m.DNSServers.IsUnknown() {
		m.DNSServers = stringList(v.DNSServers)
	}
	m.Hubs = types.Int64Value(int64(len(v.Hubs)))
	m.Status = types.StringValue(v.Status)
	m.Endpoint = types.StringValue(v.Endpoint)
	m.PublicIP = types.StringValue(v.PublicIP)
	m.Port = types.Int64Value(int64(v.Port))
	m.TariffID = keepIfNull(m.TariffID, idOrNull(v.Tariff))
	m.Location = keepIfNull(m.Location, locationOrNull(v.Location))
}

func (r *vpnServerResource) wait(ctx context.Context, project, id string, hubs int) (client.VPNServer, error) {
	var out client.VPNServer
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		v, err := r.client.GetVPNServer(ctx, project, id)
		if err != nil {
			return false, err
		}
		out = v
		if v.Status == "failed" {
			return false, fmt.Errorf("the VPN server failed: %s", v.Reason)
		}
		return (v.Status == "ready" || v.Status == "degraded") && v.Endpoint != "" && (hubs == 0 || len(v.Hubs) == hubs), nil
	})
	return out, err
}

func (r *vpnServerResource) readShare(ctx context.Context, project string, m *vpnServerModel) {
	if share, err := r.client.GetManagedCPUShare(ctx, project, "vpn", m.ID.ValueString(), ""); err == nil && share.CPUShare > 0 {
		m.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if m.CPUShare.IsUnknown() || m.CPUShare.IsNull() {
		m.CPUShare = types.Int64Value(100)
	}
}

func (r *vpnServerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpnServerModel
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
	body := map[string]any{"tariff_id": plan.TariffID.ValueString(), "name": plan.Name.ValueString(), "protocol": plan.Protocol.ValueString()}
	putString(body, "location", plan.Location)
	putString(body, "network_id", plan.NetworkID)
	putString(body, "pool_cidr", plan.PoolCIDR)
	putInt(body, "hubs", plan.Hubs)
	putInt(body, "cpu_share", plan.CPUShare)
	if c := plan.PublicIPCountry.ValueString(); c != "" {
		body["public_ip_country"] = strings.ToUpper(c)
	}
	if dns := listStrings(ctx, plan.DNSServers, &resp.Diagnostics); len(dns) > 0 {
		body["dns_servers"] = dns
	}
	v, err := r.client.OrderVPNServer(ctx, project, body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the VPN server", err)
		return
	}
	if v.ID.String() == "" {
		addError(&resp.Diagnostics, "Cannot create the VPN server", fmt.Errorf("the answer names no server"))
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(v)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = types.Int64Value(100)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if v, err = r.wait(ctx, project, v.ID.String(), 0); err != nil {
		addError(&resp.Diagnostics, "The VPN server did not become ready", err)
		return
	}
	plan.fill(v)
	r.readShare(ctx, project, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpnServerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpnServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	v, err := r.client.GetVPNServer(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the VPN server", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(v)
	r.readShare(ctx, project, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpnServerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vpnServerModel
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
	if !plan.DNSServers.IsUnknown() && !plan.DNSServers.Equal(state.DNSServers) {
		if err := r.client.SetVPNDNS(ctx, project, id, listStrings(ctx, plan.DNSServers, &resp.Diagnostics)); err != nil {
			addError(&resp.Diagnostics, "Cannot change the DNS servers of the VPN server", err)
			return
		}
	}
	if !plan.Hubs.IsUnknown() && !plan.Hubs.Equal(state.Hubs) {
		want, have := int(plan.Hubs.ValueInt64()), int(state.Hubs.ValueInt64())
		for have < want {
			n := min(want-have, 4)
			if err := r.client.AddVPNHubs(ctx, project, id, n); err != nil {
				addError(&resp.Diagnostics, "Cannot add hubs to the VPN server", err)
				return
			}
			have += n
		}
		if want < have {
			v, err := r.client.GetVPNServer(ctx, project, id)
			if err != nil {
				addError(&resp.Diagnostics, "Cannot read the VPN server", err)
				return
			}
			hubs := append([]client.VPNHub(nil), v.Hubs...)
			sort.SliceStable(hubs, func(i, j int) bool { return client.ParseID(hubs[i].ID.String()) > client.ParseID(hubs[j].ID.String()) })
			for _, h := range hubs {
				if have == want {
					break
				}
				if h.Primary {
					continue
				}
				if err := r.client.RemoveVPNHub(ctx, project, id, h.ID.String()); err != nil && !client.IsNotFound(err) {
					addError(&resp.Diagnostics, "Cannot remove a hub of the VPN server", err)
					return
				}
				have--
			}
		}
		if _, err := r.wait(ctx, project, id, want); err != nil {
			addError(&resp.Diagnostics, "The VPN server did not settle", err)
			return
		}
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) {
		if err := r.client.SetManagedCPUShare(ctx, project, "vpn", id, "", int(plan.CPUShare.ValueInt64())); err != nil {
			addError(&resp.Diagnostics, "Cannot change the CPU share of the VPN server", err)
			return
		}
	}
	v, err := r.client.GetVPNServer(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the VPN server", err)
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.fill(v)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = state.CPUShare
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *vpnServerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpnServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteVPNServer(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		if client.HasCode(err, "vpn_server_in_use") {
			err = fmt.Errorf("%w\n\nClusters still talk over this VPN server: move them to private addressing first", err)
		}
		addError(&resp.Diagnostics, "Cannot delete the VPN server", err)
	}
}

// ---------------------------------------------------------------- VPN client

type vpnClientResource struct{ base }

type vpnClientModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	ServerID  types.String `tfsdk:"server_id"`
	Name      types.String `tfsdk:"name"`
	Address   types.String `tfsdk:"address"`
	Config    types.String `tfsdk:"config"`
	Filename  types.String `tfsdk:"filename"`
}

var vpnClientName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$`)

func (r *vpnClientResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vpn_client"
}

func (r *vpnClientResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A device of a VPN server with its configuration file (`wg-quick` for WireGuard and AmneziaWG, `.ovpn` for OpenVPN). " +
			"The configuration holds the device's private key: the platform shows it once, so it lives only in the Terraform state — protect it. " +
			"Deleting the resource revokes the device.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Client id."),
			"project_id": projectAttribute(),
			"server_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_vpn_server`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Device name (1–40 letters, digits, spaces, `.`, `_`, `-`). Changed in place.",
				Validators: []validator.String{stringvalidator.RegexMatches(vpnClientName, "use 1–40 letters, digits, spaces, dots, hyphens and underscores")},
			},
			"address":  computedString("Address of the device in the VPN."),
			"config":   schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Configuration file of the device.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"filename": computedString("Suggested file name of the configuration."),
		},
	}
}

func (r *vpnClientResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <server id>/<client id> or <project id>/<server id>/<client id>. The configuration cannot be imported.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("config"), "")...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("filename"), "")...)
}

func (r *vpnClientResource) find(ctx context.Context, project, server, id string) (client.VPNClient, error) {
	clients, err := r.client.ListVPNClients(ctx, project, server)
	if err != nil {
		return client.VPNClient{}, err
	}
	for _, c := range clients {
		if c.ID.String() == id {
			return c, nil
		}
	}
	return client.VPNClient{}, &client.Error{StatusCode: 404, Code: "vpn_client_not_found", Message: "no such VPN client"}
}

func (r *vpnClientResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpnClientModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	c, err := r.client.CreateVPNClient(ctx, project, plan.ServerID.ValueString(), plan.Name.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the VPN client", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.ID, plan.Address = types.StringValue(c.Client.ID.String()), types.StringValue(c.Client.Address)
	plan.Config, plan.Filename = types.StringValue(c.Config), types.StringValue(c.Filename)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpnClientResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpnClientModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	c, err := r.find(ctx, project, state.ServerID.ValueString(), state.ID.ValueString())
	if client.IsNotFound(err) || err == nil && c.Status == "revoked" {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the VPN client", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.Name, state.Address = types.StringValue(c.Name), types.StringValue(c.Address)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpnClientResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vpnClientModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Name.Equal(state.Name) {
		if err := r.client.RenameVPNClient(ctx, state.ProjectID.ValueString(), state.ServerID.ValueString(), state.ID.ValueString(),
			plan.Name.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot rename the VPN client", err)
			return
		}
	}
	plan.ID, plan.ProjectID, plan.Address, plan.Config, plan.Filename = state.ID, state.ProjectID, state.Address, state.Config, state.Filename
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpnClientResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpnClientModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.RevokeVPNClient(ctx, state.ProjectID.ValueString(), state.ServerID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot revoke the VPN client", err)
	}
}

// ---------------------------------------------------------------- S3 bucket

type bucketResource struct{ base }

type bucketModel struct {
	ID           types.String `tfsdk:"id"`
	ProjectID    types.String `tfsdk:"project_id"`
	StorageID    types.String `tfsdk:"storage_id"`
	Name         types.String `tfsdk:"name"`
	ACL          types.String `tfsdk:"acl"`
	ForceDestroy types.Bool   `tfsdk:"force_destroy"`
	Endpoint     types.String `tfsdk:"endpoint"`
	Region       types.String `tfsdk:"region"`
	ObjectCount  types.Int64  `tfsdk:"object_count"`
	SizeBytes    types.Int64  `tfsdk:"size_bytes"`
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func (r *bucketResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_bucket"
}

func (r *bucketResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An S3 bucket on a shared object storage of the platform (`piratetm_s3_storages`), billed by the GB stored. " +
			"Access it with keys of `piratetm_s3_bucket_key`. Bucket names are global per storage.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("`<storage_id>/<name>`."),
			"project_id": projectAttribute(),
			"storage_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Storage id (see the `piratetm_s3_storages` data source).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Bucket name: 3–63 lowercase letters, digits, dots and hyphens.",
				Validators:    []validator.String{stringvalidator.RegexMatches(bucketName, "use 3–63 lowercase letters, digits, dots and hyphens")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"acl": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("private"),
				MarkdownDescription: "`private` (default) or `public-read` (anyone may read the objects; not every storage allows it). Changed in place.",
				Validators:          []validator.String{stringvalidator.OneOf("private", "public-read")},
			},
			"force_destroy": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Delete every object when the bucket is destroyed. Without it, a bucket that still holds objects cannot be destroyed.",
			},
			"endpoint":     schema.StringAttribute{Computed: true, MarkdownDescription: "S3 endpoint of the storage."},
			"region":       schema.StringAttribute{Computed: true, MarkdownDescription: "S3 region of the storage."},
			"object_count": schema.Int64Attribute{Computed: true, MarkdownDescription: "Objects in the bucket (refreshed every few minutes)."},
			"size_bytes":   schema.Int64Attribute{Computed: true, MarkdownDescription: "Bytes stored (refreshed every few minutes)."},
		},
	}
}

func (r *bucketResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <storage id>/<bucket name> or <project id>/<storage id>/<bucket name>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0]+"/"+parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("storage_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (r *bucketResource) storage(ctx context.Context, project, id string) client.Storage {
	if v, err := r.client.GetStorage(ctx, project); err == nil {
		for _, s := range v.Storages {
			if s.ID == id {
				return s
			}
		}
	}
	return client.Storage{}
}

func (m *bucketModel) fill(b client.Bucket, s client.Storage) {
	m.ID = types.StringValue(b.StorageID + "/" + b.Name)
	if b.ACL != "" {
		m.ACL = types.StringValue(b.ACL)
	}
	m.ObjectCount, m.SizeBytes = types.Int64Value(int64(b.ObjectCount)), types.Int64Value(int64(b.SizeBytes))
	m.Endpoint, m.Region = types.StringValue(s.Endpoint), types.StringValue(s.Region)
}

func (r *bucketResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	b, err := r.client.CreateBucket(ctx, project, plan.StorageID.ValueString(), plan.Name.ValueString(), plan.ACL.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the bucket", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	if b.StorageID == "" {
		b.StorageID, b.Name = plan.StorageID.ValueString(), plan.Name.ValueString()
	}
	wanted := plan.ACL
	plan.fill(b, r.storage(ctx, project, b.StorageID))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if b.Notice == "acl_not_supported" && wanted.ValueString() == "public-read" {
		addError(&resp.Diagnostics, "The bucket was created private", fmt.Errorf("this storage keeps buckets private: set acl = \"private\""))
	}
}

func (r *bucketResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	b, err := r.client.GetBucket(ctx, project, state.StorageID.ValueString(), state.Name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the bucket", err)
		return
	}
	if b.StorageID == "" {
		b.StorageID, b.Name = state.StorageID.ValueString(), state.Name.ValueString()
	}
	state.ProjectID = types.StringValue(project)
	state.fill(b, r.storage(ctx, project, b.StorageID))
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *bucketResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project := state.ProjectID.ValueString()
	if !plan.ACL.Equal(state.ACL) {
		if err := r.client.SetBucketACL(ctx, project, state.StorageID.ValueString(), state.Name.ValueString(), plan.ACL.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot change the access of the bucket", err)
			return
		}
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.Endpoint, plan.Region, plan.ObjectCount, plan.SizeBytes = state.Endpoint, state.Region, state.ObjectCount, state.SizeBytes
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, storage, name := state.ProjectID.ValueString(), state.StorageID.ValueString(), state.Name.ValueString()
	if state.ForceDestroy.ValueBool() {
		for {
			more, err := r.client.EmptyBucket(ctx, project, storage, name)
			if client.IsNotFound(err) {
				return
			}
			if err != nil {
				addError(&resp.Diagnostics, "Cannot empty the bucket", err)
				return
			}
			if !more {
				break
			}
		}
	}
	err := r.client.DeleteBucket(ctx, project, storage, name)
	if client.HasCode(err, "bucket_not_empty") {
		err = fmt.Errorf("%w\n\nThe bucket still holds objects: delete them, or set force_destroy = true and apply before destroying", err)
	}
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the bucket", err)
	}
}

// ---------------------------------------------------------------- S3 key

type bucketKeyResource struct{ base }

type bucketKeyModel struct {
	ID              types.String `tfsdk:"id"`
	ProjectID       types.String `tfsdk:"project_id"`
	StorageID       types.String `tfsdk:"storage_id"`
	Bucket          types.String `tfsdk:"bucket"`
	Permission      types.String `tfsdk:"permission"`
	AccessKeyID     types.String `tfsdk:"access_key_id"`
	SecretAccessKey types.String `tfsdk:"secret_access_key"`
}

func (r *bucketKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_bucket_key"
}

func (r *bucketKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An access key of a bucket at one permission level: `read`, `write` (upload without reading) or `readwrite`. " +
			"A bucket has one key per level: a new key of a level replaces the old one. The secret is shown once and lives only in the Terraform state.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("`<storage_id>/<bucket>/<permission>`."),
			"project_id": projectAttribute(),
			"storage_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Storage of the bucket.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"bucket": schema.StringAttribute{
				Required: true, MarkdownDescription: "Bucket name.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"permission": schema.StringAttribute{
				Required: true, MarkdownDescription: "`read`, `write` or `readwrite`.",
				Validators:    []validator.String{stringvalidator.OneOf("read", "write", "readwrite")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"access_key_id":     computedString("Access key id."),
			"secret_access_key": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Secret access key.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *bucketKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	k, err := r.client.IssueBucketKey(ctx, project, plan.StorageID.ValueString(), plan.Bucket.ValueString(), plan.Permission.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot issue the bucket key", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.ID = types.StringValue(plan.StorageID.ValueString() + "/" + plan.Bucket.ValueString() + "/" + plan.Permission.ValueString())
	plan.AccessKeyID, plan.SecretAccessKey = types.StringValue(k.AccessKeyID), types.StringValue(k.SecretAccessKey)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	keys, err := r.client.ListBucketKeys(ctx, project, state.StorageID.ValueString(), state.Bucket.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the bucket keys", err)
		return
	}
	for _, k := range keys {
		// A key replaced or revoked elsewhere is a new key: issue it again.
		if k.Permission == state.Permission.ValueString() && k.State == "active" && k.AccessKeyID == state.AccessKeyID.ValueString() {
			state.ProjectID = types.StringValue(project)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *bucketKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan bucketKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.RevokeBucketKey(ctx, state.ProjectID.ValueString(), state.StorageID.ValueString(), state.Bucket.ValueString(),
		state.Permission.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot revoke the bucket key", err)
	}
}

// ---------------------------------------------------------------- storages

type storagesDataSource struct{ dataBase }

type storagesModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	Storages  types.List   `tfsdk:"storages"`
}

var storageAttrTypes = map[string]attr.Type{"id": types.StringType, "name": types.StringType, "endpoint": types.StringType,
	"region": types.StringType, "path_style": types.BoolType, "available": types.BoolType, "location": types.StringType}

func (d *storagesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_storages"
}

func (d *storagesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "The shared object storages buckets can be made on.",
		Attributes: map[string]dsschema.Attribute{
			"project_id": dsschema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project (default — the provider's)."},
			"storages": dsschema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The storages.",
				NestedObject: dsschema.NestedAttributeObject{Attributes: map[string]dsschema.Attribute{
					"id":         dsschema.StringAttribute{Computed: true, MarkdownDescription: "Storage id: pass it as `storage_id`."},
					"name":       dsschema.StringAttribute{Computed: true, MarkdownDescription: "Name."},
					"endpoint":   dsschema.StringAttribute{Computed: true, MarkdownDescription: "S3 endpoint."},
					"region":     dsschema.StringAttribute{Computed: true, MarkdownDescription: "S3 region."},
					"path_style": dsschema.BoolAttribute{Computed: true, MarkdownDescription: "Whether clients must use path-style addressing."},
					"available":  dsschema.BoolAttribute{Computed: true, MarkdownDescription: "Whether new buckets can be made."},
					"location":   dsschema.StringAttribute{Computed: true, MarkdownDescription: "Location id."},
				}},
			},
		},
	}
}

func (d *storagesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg storagesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := d.project(ctx, cfg.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	v, err := d.client.GetStorage(ctx, project)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the storages", err)
		return
	}
	out := make([]attr.Value, 0, len(v.Storages))
	for _, s := range v.Storages {
		loc := ""
		if s.Location != nil {
			loc = s.Location.ID
		}
		out = append(out, types.ObjectValueMust(storageAttrTypes, map[string]attr.Value{
			"id": types.StringValue(s.ID), "name": types.StringValue(s.Name), "endpoint": types.StringValue(s.Endpoint),
			"region": types.StringValue(s.Region), "path_style": types.BoolValue(s.PathStyle), "available": types.BoolValue(s.Available),
			"location": types.StringValue(loc)}))
	}
	cfg.ProjectID = types.StringValue(project)
	cfg.Storages = types.ListValueMust(types.ObjectType{AttrTypes: storageAttrTypes}, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
