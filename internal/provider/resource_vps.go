package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() { registerResource(newVPSResource) }

type vpsResource struct{ base }

func newVPSResource() resource.Resource { return &vpsResource{} }

type vpsModel struct {
	ID              types.String   `tfsdk:"id"`
	ProjectID       types.String   `tfsdk:"project_id"`
	Name            types.String   `tfsdk:"name"`
	Location        types.String   `tfsdk:"location"`
	TariffID        types.String   `tfsdk:"tariff_id"`
	Image           types.String   `tfsdk:"image"`
	CPUShare        types.Int64    `tfsdk:"cpu_share"`
	RootDiskTier    types.String   `tfsdk:"root_disk_tier"`
	SSHKeyIDs       types.Set      `tfsdk:"ssh_key_ids"`
	SSHTemplateID   types.String   `tfsdk:"ssh_template_id"`
	UserData        types.String   `tfsdk:"user_data"`
	Password        types.String   `tfsdk:"password"`
	NetworkID       types.String   `tfsdk:"network_id"`
	ExtraNetworkIDs types.List     `tfsdk:"extra_network_ids"`
	PublicIPCountry types.String   `tfsdk:"public_ip_country"`
	PublicIPCount   types.Int64    `tfsdk:"public_ip_count"`
	PublicIPWait    types.Bool     `tfsdk:"public_ip_wait"`
	DataDisks       types.List     `tfsdk:"data_disks"`
	PowerState      types.String   `tfsdk:"power_state"`
	Status          types.String   `tfsdk:"status"`
	ServerID        types.String   `tfsdk:"server_id"`
	IPv4Address     types.String   `tfsdk:"ipv4_address"`
	PublicIPv4      types.List     `tfsdk:"public_ipv4"`
	PrivateIPv4     types.String   `tfsdk:"private_ipv4"`
	IPv6Address     types.String   `tfsdk:"ipv6_address"`
	OSName          types.String   `tfsdk:"os_name"`
	CPU             types.Int64    `tfsdk:"cpu"`
	RAMMB           types.Int64    `tfsdk:"ram_mb"`
	DiskGB          types.Int64    `tfsdk:"disk_gb"`
	CreatedAt       types.String   `tfsdk:"created_at"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

type dataDiskModel struct {
	Media  types.String `tfsdk:"media"`
	SizeGB types.Int64  `tfsdk:"size_gb"`
	Tier   types.String `tfsdk:"tier"`
}

var dataDiskType = map[string]attr.Type{"media": types.StringType, "size_gb": types.Int64Type, "tier": types.StringType}

const (
	powerRunning = "running"
	powerStopped = "stopped"
)

func (r *vpsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vps"
}

func (r *vpsResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new server.", "Changing it creates a new server.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A virtual server ordered by a VPS tariff in a location. The server is billed by the hour from the account's balance " +
			"from the moment it runs until it is deleted.\n\n" +
			"In place, without a new server: `name`, `tariff_id` (the server restarts), `cpu_share`, `power_state`, `password`, " +
			"and `image` — **a new image reinstalls the server: everything on its system disk is lost**, while the server keeps its id, " +
			"addresses and extra disks. Everything else replaces the server.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Server id (numeric)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Server name (1–63 characters). Changed in place.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 63)},
			},
			"location": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Location id (see the `piratetm_locations` data source).",
				PlanModifiers:       replace,
			},
			"tariff_id": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "VPS tariff id (see the `piratetm_tariffs` data source with `service = \"vps\"`). " +
					"Changed in place: the server restarts with the new size.",
			},
			"image": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Image id (see the `piratetm_images` data source). " +
					"**Changing it reinstalls the server in place and erases its system disk.**",
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Guaranteed share of the vCPUs, 10–100 percent (default 100 — whole CPUs). " +
					"The server bursts to all its vCPUs while the host is idle. Only tariffs priced from the platform cost sell less than 100. " +
					"Changed in place, at most once an hour.",
				Validators:    []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"root_disk_tier": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Performance (IOPS) tier of the system disk; left out — the included tier.",
				PlanModifiers:       replace,
			},
			"ssh_key_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "Ids of `piratetm_ssh_key` resources a Linux server is created with.",
				Validators:          []validator.Set{setvalidator.ValueStringsAre(stringvalidator.RegexMatches(numericID, "must be a numeric SSH key id"))},
				PlanModifiers:       []planmodifier.Set{setplanmodifier.RequiresReplaceIf(setStateKnown, "Changing it creates a new server.", "Changing it creates a new server.")},
			},
			"ssh_template_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "SSH template of the project (its key is kept in the project's Vault): a Linux server gets its key, " +
					"and the web consoles log in with it.",
				PlanModifiers: replace,
			},
			"user_data": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "cloud-init user data run on the first boot. It is never read back from the platform.",
				PlanModifiers:       replace,
			},
			"password": schema.StringAttribute{
				Optional:  true,
				Computed:  true,
				Sensitive: true,
				MarkdownDescription: "Password of the server's user (Administrator on Windows). Left out on a Windows image, the platform generates " +
					"one and it is kept here. Changed in place.",
				Validators:    []validator.String{stringvalidator.LengthBetween(8, 128)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"network_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Network of the first network card: a `piratetm_network` id or a project network `default:<…>`; left out — the project's network of the location.",
				PlanModifiers:       replace,
			},
			"extra_network_ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "More network cards on networks of the same location (up to 4).",
				Validators:          []validator.List{listvalidator.SizeAtMost(4)},
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplaceIf(listStateKnown, "Changing it creates a new server.", "Changing it creates a new server.")},
			},
			"public_ip_country": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Country (ISO 3166 alpha-2) of the public IPv4 addresses the server is created with " +
					"(see the `piratetm_public_ip_countries` data source); left out — none. " +
					"To add or remove addresses later without a new server use `piratetm_vps_public_ip`.",
				Validators:    []validator.String{stringvalidator.RegexMatches(countryCode, "must be a two-letter country code")},
				PlanModifiers: replace,
			},
			"public_ip_count": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "How many public addresses of `public_ip_country` the server is created with (default 1).",
				Validators:          []validator.Int64{int64validator.Between(1, 32)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplaceIf(int64StateKnown, "Changing it creates a new server.", "Changing it creates a new server.")},
			},
			"public_ip_wait": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Agree to wait (up to 12 hours) for addresses of a country none is free of now. " +
					"Terraform does not wait for them then. Only used when the server is created.",
			},
			"data_disks": schema.ListNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Extra disks made with the server (up to 4). To add or grow disks later without a new server use `piratetm_vps_disk`.",
				Validators:          []validator.List{listvalidator.SizeAtMost(4)},
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplaceIf(listStateKnown, "Changing it creates a new server.", "Changing it creates a new server.")},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"media": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "`nvme`, `ssd` or `hdd` (the media the location has).",
							Validators:          []validator.String{stringvalidator.OneOf("nvme", "ssd", "hdd")},
						},
						"size_gb": schema.Int64Attribute{
							Required:            true,
							MarkdownDescription: "Size, 1–10000 GB.",
							Validators:          []validator.Int64{int64validator.Between(1, 10000)},
						},
						"tier": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Performance (IOPS) tier; left out — the included tier.",
						},
					},
				},
			},
			"power_state": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(powerRunning),
				MarkdownDescription: "`running` (default) or `stopped`. A stopped server is still billed. Changed in place.",
				Validators:          []validator.String{stringvalidator.OneOf(powerRunning, powerStopped)},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Status reported by the platform: `creating`, `active`, `running`, `stopped`, `reinstalling`, `error`, …",
			},
			"server_id":    computedString("Stable server key of the platform."),
			"ipv4_address": schema.StringAttribute{Computed: true, MarkdownDescription: "First public IPv4 address (empty when the server has none)."},
			"public_ipv4": schema.ListAttribute{
				ElementType: types.StringType, Computed: true,
				MarkdownDescription: "Every public IPv4 address of the server.",
			},
			"private_ipv4": schema.StringAttribute{Computed: true, MarkdownDescription: "Address in the project's private network."},
			"ipv6_address": schema.StringAttribute{Computed: true, MarkdownDescription: "IPv6 address, when the server has one."},
			"os_name":      schema.StringAttribute{Computed: true, MarkdownDescription: "Operating system as the platform reports it."},
			"cpu":          schema.Int64Attribute{Computed: true, MarkdownDescription: "vCPUs."},
			"ram_mb":       schema.Int64Attribute{Computed: true, MarkdownDescription: "Memory, MB."},
			"disk_gb":      schema.Int64Attribute{Computed: true, MarkdownDescription: "System disk, GB."},
			"created_at":   computedString("Creation time."),
		},
	}
}

func (r *vpsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <server id> or <project id>/<server id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

// fill copies what the platform reports about the server into the model;
// the order arguments (tariff, image, location, keys…) stay as configured.
func (m *vpsModel) fill(v client.VPS, public []string) {
	m.ID = types.StringValue(v.ID.String())
	m.Name = types.StringValue(v.Name)
	m.Status = types.StringValue(v.Status)
	m.ServerID = types.StringValue(v.ServerID)
	m.PublicIPv4 = stringList(public)
	if len(public) > 0 {
		m.IPv4Address = types.StringValue(public[0])
	} else {
		m.IPv4Address = types.StringValue("")
	}
	m.PrivateIPv4 = types.StringValue(v.PrivateIPv4())
	m.IPv6Address = types.StringValue(v.IPv6)
	m.OSName = types.StringValue(v.OSName)
	m.CPU = types.Int64Value(int64(v.CPU))
	m.RAMMB = types.Int64Value(int64(v.RAM))
	m.DiskGB = types.Int64Value(int64(v.Storage))
	m.CreatedAt = types.StringValue(v.CreatedAt)
	switch v.Status {
	case client.VPSRunning, client.VPSActive:
		m.PowerState = types.StringValue(powerRunning)
	case client.VPSStopped:
		m.PowerState = types.StringValue(powerStopped)
	default:
		if m.PowerState.IsNull() || m.PowerState.IsUnknown() {
			m.PowerState = types.StringValue(powerRunning)
		}
	}
}

func (r *vpsResource) orderInput(ctx context.Context, plan vpsModel, diags *diag.Diagnostics) client.VPSOrderInput {
	in := client.VPSOrderInput{
		TariffID:        plan.TariffID.ValueString(),
		Location:        plan.Location.ValueString(),
		Image:           plan.Image.ValueString(),
		Name:            plan.Name.ValueString(),
		SSHProfileID:    plan.SSHTemplateID.ValueString(),
		UserData:        plan.UserData.ValueString(),
		Password:        plan.Password.ValueString(),
		PublicIPCountry: strings.ToUpper(plan.PublicIPCountry.ValueString()),
		PublicIPWait:    plan.PublicIPWait.ValueBool(),
		NetworkID:       plan.NetworkID.ValueString(),
		ExtraNetworkIDs: listStrings(ctx, plan.ExtraNetworkIDs, diags),
		RootDiskTier:    plan.RootDiskTier.ValueString(),
	}
	if !plan.CPUShare.IsNull() && !plan.CPUShare.IsUnknown() {
		in.CPUShare = int(plan.CPUShare.ValueInt64())
	}
	if in.PublicIPCountry != "" {
		in.PublicIPCount = 1
		if !plan.PublicIPCount.IsNull() && !plan.PublicIPCount.IsUnknown() {
			in.PublicIPCount = int(plan.PublicIPCount.ValueInt64())
		}
	} else if !plan.PublicIPCount.IsNull() && !plan.PublicIPCount.IsUnknown() {
		diags.AddAttributeError(path.Root("public_ip_count"), "public_ip_country is required", "Name the country of the addresses with public_ip_country.")
	}
	for _, id := range listStrings(ctx, plan.SSHKeyIDs, diags) {
		in.SSHKeyIDs = append(in.SSHKeyIDs, client.ParseID(id))
	}
	if !plan.DataDisks.IsNull() && !plan.DataDisks.IsUnknown() {
		var disks []dataDiskModel
		diags.Append(plan.DataDisks.ElementsAs(ctx, &disks, false)...)
		for _, d := range disks {
			in.DataDisks = append(in.DataDisks, client.DataDiskInput{Media: d.Media.ValueString(), SizeGB: int(d.SizeGB.ValueInt64()),
				Tier: d.Tier.ValueString()})
		}
	}
	return in
}

func (r *vpsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 30*time.Minute)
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
	in := r.orderInput(ctx, plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	order, err := r.client.OrderVPS(ctx, project, in)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the server", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	if order.Access != nil && order.Access.Password != "" {
		plan.Password = types.StringValue(order.Access.Password)
	}
	// The platform may answer before the server has its numeric id: find it
	// by its stable key.
	id := order.ID
	if id == "" {
		err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
			servers, err := r.client.ListVPS(ctx, project)
			if err != nil {
				return false, err
			}
			for _, s := range servers {
				if s.ServerID == order.ServerID && s.ID.String() != "" {
					id = s.ID.String()
					return true, nil
				}
			}
			return false, nil
		})
		if err != nil {
			addError(&resp.Diagnostics, "The server was ordered but did not appear", fmt.Errorf("server %s: %w", order.ServerID, err))
			return
		}
	}
	plan.ID = types.StringValue(id)
	plan.ServerID = types.StringValue(order.ServerID)
	r.unknownsToNull(&plan)
	// Saved at once: a failed wait leaves the server in the state (tainted),
	// so the next apply replaces it instead of ordering a second one.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)

	v, err := r.waitReady(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "The server did not start", err)
		return
	}
	public, err := r.publicIPs(ctx, project, v)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the addresses of the server", err)
		return
	}
	plan.fill(v, public)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)

	// A password asked for a Linux server is set once it runs.
	if !plan.Password.IsNull() && plan.Password.ValueString() != "" && order.Access == nil {
		if _, err := r.client.SetVPSPassword(ctx, project, id, plan.Password.ValueString()); err != nil {
			addError(&resp.Diagnostics, "The server runs but its password was not set", err)
			return
		}
	}
	// Addresses asked with the server are attached once it runs.
	if in.PublicIPCount > 0 && !in.PublicIPWait {
		ipCtx, stop := context.WithTimeout(ctx, publicIPWait)
		got, err := r.waitAddresses(ipCtx, project, id, in.PublicIPCount)
		stop()
		if err != nil {
			resp.Diagnostics.AddWarning("Public addresses are not attached yet",
				fmt.Sprintf("The server runs, but it has %d of %d public addresses so far (%v). They are attached in the background; refresh to see them.",
					len(got), in.PublicIPCount, err))
		}
	}
	if plan.PowerState.ValueString() == powerStopped {
		if v, err = r.power(ctx, project, id, "stop"); err != nil {
			addError(&resp.Diagnostics, "The server was created but did not stop", err)
			return
		}
	}
	if share, err := r.client.GetCPUShare(ctx, project, id); err == nil && share.CPUShare > 0 {
		plan.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if plan.CPUShare.IsUnknown() || plan.CPUShare.IsNull() {
		plan.CPUShare = types.Int64Value(100)
	}
	if v, err = r.client.GetVPS(ctx, project, id); err != nil {
		addError(&resp.Diagnostics, "Cannot read the server", err)
		return
	}
	if public, err = r.publicIPs(ctx, project, v); err != nil {
		addError(&resp.Diagnostics, "Cannot read the addresses of the server", err)
		return
	}
	plan.fill(v, public)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// unknownsToNull settles the computed values a partial state would leave unknown.
func (r *vpsResource) unknownsToNull(m *vpsModel) {
	if m.Password.IsUnknown() {
		m.Password = types.StringNull()
	}
	if m.CPUShare.IsUnknown() {
		m.CPUShare = types.Int64Null()
	}
	for _, s := range []*types.String{&m.Status, &m.IPv4Address, &m.PrivateIPv4, &m.IPv6Address, &m.OSName, &m.CreatedAt} {
		if s.IsUnknown() {
			*s = types.StringValue("")
		}
	}
	for _, n := range []*types.Int64{&m.CPU, &m.RAMMB, &m.DiskGB} {
		if n.IsUnknown() {
			*n = types.Int64Value(0)
		}
	}
	if m.PublicIPv4.IsUnknown() {
		m.PublicIPv4 = stringList(nil)
	}
}

// publicIPs lists the public IPv4 addresses of a server; an API without
// the assignment list falls back to the addresses the server's cards carry.
func (r *vpsResource) publicIPs(ctx context.Context, project string, v client.VPS) ([]string, error) {
	out, err := r.client.ServerPublicIPv4(ctx, project, v)
	if client.IsNotFound(err) {
		return v.PublicIPv4(), nil
	}
	return out, err
}

// publicIPWait bounds how long a create waits for the addresses it asked.
var publicIPWait = 10 * time.Minute

func (r *vpsResource) waitReady(ctx context.Context, project, id string) (client.VPS, error) {
	var out client.VPS
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		v, err := r.client.GetVPS(ctx, project, id)
		if err != nil {
			if client.IsNotFound(err) {
				return false, nil // listed a moment later
			}
			return false, err
		}
		out = v
		switch v.Status {
		case client.VPSActive, client.VPSRunning, client.VPSStopped:
			return true, nil
		case client.VPSError, client.VPSFailed:
			reason := v.Failure()
			if reason == "" {
				reason = "no reason was reported"
			}
			return false, fmt.Errorf("the server is in status %s: %s", v.Status, reason)
		case client.VPSDeleted, client.VPSDeleting:
			return false, fmt.Errorf("the server is being deleted")
		}
		return false, nil
	})
	return out, err
}

func (r *vpsResource) waitAddresses(ctx context.Context, project, id string, want int) ([]string, error) {
	var out []string
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		v, err := r.client.GetVPS(ctx, project, id)
		if err != nil {
			return false, err
		}
		if out, err = r.publicIPs(ctx, project, v); err != nil {
			return false, err
		}
		return len(out) >= want, nil
	})
	return out, err
}

// power starts or stops a server and waits for the status.
func (r *vpsResource) power(ctx context.Context, project, id, action string) (client.VPS, error) {
	if err := r.client.VPSPower(ctx, project, id, action); err != nil {
		return client.VPS{}, err
	}
	want := client.VPSRunning
	if action == "stop" {
		want = client.VPSStopped
	}
	var out client.VPS
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		v, err := r.client.GetVPS(ctx, project, id)
		if err != nil {
			return false, err
		}
		out = v
		if v.Status == client.VPSError || v.Status == client.VPSFailed {
			return false, fmt.Errorf("the server is in status %s: %s", v.Status, v.Failure())
		}
		return v.Status == want || want == client.VPSRunning && v.Status == client.VPSActive, nil
	})
	return out, err
}

// waitResize waits for a tariff or CPU share change to finish.
func (r *vpsResource) waitResize(ctx context.Context, project, id string) error {
	return waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		st, err := r.client.GetResize(ctx, project, id)
		if err != nil {
			if client.IsNotFound(err) {
				return true, nil
			}
			return false, err
		}
		switch strings.ToLower(st.State) {
		case "", "done", "succeeded", "success", "completed", "finished", "applied", "idle":
			return true, nil
		case "failed", "error":
			return false, fmt.Errorf("the change failed: %s", st.Error)
		}
		return false, nil
	})
}

// waitReinstall waits for a reinstall to finish and the server to run.
func (r *vpsResource) waitReinstall(ctx context.Context, project, id string) (client.VPS, error) {
	// The reinstall may not be reported at once: give it a moment.
	select {
	case <-ctx.Done():
		return client.VPS{}, ctx.Err()
	case <-time.After(min(pollInterval, 5*time.Second)):
	}
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		st, err := r.client.GetReinstall(ctx, project, id)
		if err != nil {
			if client.IsNotFound(err) {
				return true, nil
			}
			return false, err
		}
		switch strings.ToLower(st.State) {
		case "failed", "error":
			reason := st.ErrorCode
			if reason == "" {
				reason = st.Error
			}
			return false, fmt.Errorf("the reinstall failed: %s", reason)
		case "running", "pending", "queued", "reinstalling", "started":
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return client.VPS{}, err
	}
	return r.waitReady(ctx, project, id)
}

func (r *vpsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	v, err := r.client.GetVPS(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) || err == nil && (v.Status == client.VPSDeleted || v.Status == client.VPSDeleting) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the server", err)
		return
	}
	public, err := r.publicIPs(ctx, project, v)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the addresses of the server", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(v, public)
	if share, err := r.client.GetCPUShare(ctx, project, state.ID.ValueString()); err == nil && share.CPUShare > 0 {
		state.CPUShare = types.Int64Value(int64(share.CPUShare))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vpsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 30*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	save := func() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	}

	if !plan.Name.Equal(state.Name) {
		if err := r.client.RenameVPS(ctx, project, id, plan.Name.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot rename the server", err)
			return
		}
		state.Name = plan.Name
		save()
	}
	// A value missing from the state (an imported server) is adopted from
	// the configuration: it is never applied as a change.
	if !plan.TariffID.Equal(state.TariffID) {
		if !state.TariffID.IsNull() {
			if err := r.client.ChangeVPSTariff(ctx, project, id, plan.TariffID.ValueString()); err != nil {
				addError(&resp.Diagnostics, "Cannot change the tariff of the server", err)
				return
			}
			if err := r.waitResize(ctx, project, id); err != nil {
				addError(&resp.Diagnostics, "The tariff change did not finish", err)
				return
			}
			if _, err := r.waitReady(ctx, project, id); err != nil {
				addError(&resp.Diagnostics, "The server did not come back after the tariff change", err)
				return
			}
		}
		state.TariffID = plan.TariffID
		save()
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) {
		if err := r.client.SetCPUShare(ctx, project, id, int(plan.CPUShare.ValueInt64())); err != nil {
			addError(&resp.Diagnostics, "Cannot change the CPU share of the server", err)
			return
		}
		if err := r.waitResize(ctx, project, id); err != nil {
			addError(&resp.Diagnostics, "The CPU share change did not finish", err)
			return
		}
		state.CPUShare = plan.CPUShare
		save()
	}
	if !plan.Image.Equal(state.Image) {
		if !state.Image.IsNull() {
			access, err := r.client.ReinstallVPS(ctx, project, id, plan.Image.ValueString(), plan.Password.ValueString())
			if err != nil {
				addError(&resp.Diagnostics, "Cannot reinstall the server", err)
				return
			}
			if access != nil && access.Password != "" {
				state.Password = types.StringValue(access.Password)
			}
			if _, err := r.waitReinstall(ctx, project, id); err != nil {
				addError(&resp.Diagnostics, "The reinstall did not finish", err)
				return
			}
		}
		state.Image = plan.Image
		save()
	}
	if !plan.Password.IsUnknown() && !plan.Password.IsNull() && !plan.Password.Equal(state.Password) {
		if _, err := r.client.SetVPSPassword(ctx, project, id, plan.Password.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot set the password of the server", err)
			return
		}
		state.Password = plan.Password
		save()
	}
	if !plan.PowerState.Equal(state.PowerState) {
		action := "start"
		if plan.PowerState.ValueString() == powerStopped {
			action = "stop"
		}
		if _, err := r.power(ctx, project, id, action); err != nil {
			addError(&resp.Diagnostics, "Cannot "+action+" the server", err)
			return
		}
	}
	v, err := r.client.GetVPS(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the server", err)
		return
	}
	public, err := r.publicIPs(ctx, project, v)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the addresses of the server", err)
		return
	}
	// Arguments without an API to change them (create-time only) follow the plan.
	plan.ID, plan.ProjectID, plan.ServerID = state.ID, state.ProjectID, state.ServerID
	plan.Password = state.Password
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = state.CPUShare
	}
	plan.fill(v, public)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *vpsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	if err := r.client.DeleteVPS(ctx, project, id); err != nil {
		if client.IsNotFound(err) {
			return
		}
		addError(&resp.Diagnostics, "Cannot delete the server", err)
		return
	}
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		v, err := r.client.GetVPS(ctx, project, id)
		if client.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return v.Status == client.VPSDeleted, nil
	})
	if err != nil {
		addError(&resp.Diagnostics, "The server was not deleted in time", err)
	}
}
