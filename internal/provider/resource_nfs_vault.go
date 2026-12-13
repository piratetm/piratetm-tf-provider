package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerResource(func() resource.Resource { return &nfsServerResource{} })
	registerResource(func() resource.Resource { return &nfsShareResource{} })
	registerResource(func() resource.Resource { return &vaultClusterResource{} })
}

func managedImport(what string) func(context.Context, resource.ImportStateRequest, *resource.ImportStateResponse) {
	return func(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
		project, parts, err := importParts(req.ID, 1)
		if err != nil {
			resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <"+what+" id> or <project id>/<"+what+" id>.")
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
	}
}

// ---------------------------------------------------------------- NFS server

type nfsServerResource struct{ base }

type nfsServerModel struct {
	ID           types.String   `tfsdk:"id"`
	ProjectID    types.String   `tfsdk:"project_id"`
	Name         types.String   `tfsdk:"name"`
	TariffID     types.String   `tfsdk:"tariff_id"`
	Location     types.String   `tfsdk:"location"`
	Version      types.String   `tfsdk:"version"`
	NetworkID    types.String   `tfsdk:"network_id"`
	DiskGB       types.Int64    `tfsdk:"disk_gb"`
	CPUShare     types.Int64    `tfsdk:"cpu_share"`
	Status       types.String   `tfsdk:"status"`
	MountAddress types.String   `tfsdk:"mount_address"`
	Domain       types.String   `tfsdk:"idmap_domain"`
	Timeouts     timeouts.Value `tfsdk:"timeouts"`
}

func (r *nfsServerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_nfs_server"
}

func (r *nfsServerResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new server.", "Changing it creates a new server.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A managed NFS server (NFS-Ganesha) in the project's private network. Its disk holds the shares " +
			"(`piratetm_nfs_share`); the tariff's disk is included, every extra GB is billed.\n\n" +
			"In place: `disk_gb` (grows only; the server restarts), `tariff_id`, `cpu_share` and a newer `version` of the same major.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Server id (`nfs-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Server name: 3–32 lowercase letters, digits and `-`, unique in the project.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: replace,
			},
			"tariff_id": schema.StringAttribute{Required: true, MarkdownDescription: "NFS tariff (`service = \"nfs\"`). Changed in place."},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new server.", "Changing it creates a new server.")},
			},
			"version": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "NFS-Ganesha version (default — the catalog's). A newer one of the same major is applied in place.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"network_id": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Private network (default — the project network of the location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new server.", "Changing it creates a new server.")},
			},
			"disk_gb": schema.Int64Attribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Disk size, GB (default — the tariff's; at most 16384). Grows in place; a smaller disk creates a new server.",
				Validators:          []validator.Int64{int64validator.Between(1, 16384)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIf(shrinks,
					"A smaller disk creates a new server.", "A smaller disk creates a new server.")},
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share, 10–100 % (default 100).",
				Validators:    []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"status":        schema.StringAttribute{Computed: true, MarkdownDescription: "`provisioning`, `ready`, `degraded`, `offline`, `maintenance`, `failed` or `deleting`."},
			"mount_address": schema.StringAttribute{Computed: true, MarkdownDescription: "Private address clients mount the shares from."},
			"idmap_domain":  schema.StringAttribute{Computed: true, MarkdownDescription: "NFSv4 idmap domain clients put in `/etc/idmapd.conf`."},
		},
	}
}

func (r *nfsServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("server")(ctx, req, resp)
}

func (m *nfsServerModel) fill(s client.NFSServer) {
	m.ID = types.StringValue(s.ID)
	m.Name = types.StringValue(s.Name)
	m.Version = types.StringValue(s.Version)
	m.Status = types.StringValue(s.Status)
	m.MountAddress = types.StringValue(s.MountAddress)
	m.Domain = types.StringValue(s.Spec.Domain)
	m.TariffID = keepIfNull(m.TariffID, idOrNull(s.Tariff))
	m.Location = keepIfNull(m.Location, locationOrNull(s.Location))
	if s.Network != nil && s.Network.ID != "" {
		m.NetworkID = types.StringValue(s.Network.ID)
	} else if m.NetworkID.IsUnknown() {
		m.NetworkID = types.StringNull()
	}
	if s.Storage != nil && s.Storage.DiskGB > 0 {
		m.DiskGB = types.Int64Value(int64(s.Storage.DiskGB))
	} else if m.DiskGB.IsUnknown() {
		m.DiskGB = types.Int64Null()
	}
}

func (r *nfsServerResource) reader(project, id string) func(context.Context) (managedState, error) {
	return func(ctx context.Context) (managedState, error) {
		d, err := r.client.GetNFSServer(ctx, project, id)
		if err != nil {
			return managedState{}, err
		}
		return managedState{status: d.Server.Status, message: d.Server.StatusMessage, op: d.Operation}, nil
	}
}

func (r *nfsServerResource) refresh(ctx context.Context, project string, m *nfsServerModel, diags *diag.Diagnostics) bool {
	d, err := r.client.GetNFSServer(ctx, project, m.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		addError(diags, "Cannot read the NFS server", err)
		return true
	}
	m.fill(d.Server)
	if share, err := r.client.GetManagedCPUShare(ctx, project, "nfs", m.ID.ValueString(), ""); err == nil && share.CPUShare > 0 {
		m.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if m.CPUShare.IsUnknown() || m.CPUShare.IsNull() {
		m.CPUShare = types.Int64Value(100)
	}
	return true
}

func (r *nfsServerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan nfsServerModel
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
	putString(body, "network_id", plan.NetworkID)
	putInt(body, "disk_gb", plan.DiskGB)
	putInt(body, "cpu_share", plan.CPUShare)
	raw, err := r.client.OrderManaged(ctx, project, "nfs", body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the NFS server", err)
		return
	}
	var created client.NFSDetail
	if err := json.Unmarshal(raw, &created); err != nil || created.Server.ID == "" {
		addError(&resp.Diagnostics, "Cannot create the NFS server", fmt.Errorf("the answer names no server: %v", err))
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(created.Server)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = types.Int64Value(100)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if err := waitManagedUp(ctx, r.reader(project, created.Server.ID)); err != nil {
		addError(&resp.Diagnostics, "The NFS server did not become ready", err)
		return
	}
	r.refresh(ctx, project, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *nfsServerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state nfsServerModel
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

func (r *nfsServerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state nfsServerModel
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
	step := func(what string, call func() error) bool {
		if err := call(); err != nil {
			addError(&resp.Diagnostics, "Cannot change the "+what+" of the NFS server", err)
			return false
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The "+what+" change did not finish", err)
			return false
		}
		return true
	}
	if !plan.TariffID.Equal(state.TariffID) && !state.TariffID.IsNull() &&
		!step("tariff", func() error { return r.client.ChangeNFSTariff(ctx, project, id, plan.TariffID.ValueString()) }) {
		return
	}
	if !plan.DiskGB.IsUnknown() && plan.DiskGB.ValueInt64() > state.DiskGB.ValueInt64() &&
		!step("disk", func() error { return r.client.GrowNFSDisk(ctx, project, id, int(plan.DiskGB.ValueInt64())) }) {
		return
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) &&
		!step("CPU share", func() error {
			return r.client.SetManagedCPUShare(ctx, project, "nfs", id, "", int(plan.CPUShare.ValueInt64()))
		}) {
		return
	}
	if !plan.Version.IsUnknown() && !plan.Version.IsNull() && !plan.Version.Equal(state.Version) &&
		!step("version", func() error { return r.client.UpgradeNFSServer(ctx, project, id, plan.Version.ValueString()) }) {
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	if !r.refresh(ctx, project, &plan, &resp.Diagnostics) {
		addError(&resp.Diagnostics, "The NFS server is gone", fmt.Errorf("server %s", id))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *nfsServerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state nfsServerModel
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
	read := r.reader(project, id)
	// An operation still running (a share change) answers 409: wait for it first.
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		err := r.client.DeleteNFSServer(ctx, project, id)
		switch {
		case err == nil || client.IsNotFound(err):
			return true, nil
		case client.HasCode(err, "operation_running"):
			return false, nil
		}
		return false, err
	})
	if err == nil {
		err = waitManagedGone(ctx, read)
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot delete the NFS server", err)
	}
}

// ---------------------------------------------------------------- NFS share

type nfsShareResource struct{ base }

type nfsShareModel struct {
	ID           types.String   `tfsdk:"id"`
	ProjectID    types.String   `tfsdk:"project_id"`
	ServerID     types.String   `tfsdk:"server_id"`
	Name         types.String   `tfsdk:"name"`
	NFSVersion   types.String   `tfsdk:"nfs_version"`
	Squash       types.String   `tfsdk:"squash"`
	ReadOnly     types.Bool     `tfsdk:"read_only"`
	AllowedCIDRs types.Set      `tfsdk:"allowed_cidrs"`
	QuotaBytes   types.Int64    `tfsdk:"quota_bytes"`
	KeepData     types.Bool     `tfsdk:"keep_data_on_destroy"`
	Path         types.String   `tfsdk:"export_path"`
	MountCommand types.String   `tfsdk:"mount_command"`
	Fstab        types.String   `tfsdk:"fstab"`
	Status       types.String   `tfsdk:"status"`
	Timeouts     timeouts.Value `tfsdk:"timeouts"`
}

func (r *nfsShareResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_nfs_share"
}

func (r *nfsShareResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks:              map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A share (export) of a managed NFS server: a directory clients of the project's networks mount.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Share id."),
			"project_id": projectAttribute(),
			"server_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_nfs_server`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Share name: 3–32 lowercase letters, digits and `-`, unique on the server.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"nfs_version": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("4.1"),
				MarkdownDescription: "`4.1` (default), `4.0` or `3`.",
				Validators:          []validator.String{stringvalidator.OneOf("4.1", "4.0", "3")},
			},
			"squash": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("root_squash"),
				MarkdownDescription: "`root_squash` (default), `all_squash` or `no_root_squash`.",
				Validators:          []validator.String{stringvalidator.OneOf("root_squash", "all_squash", "no_root_squash")},
			},
			"read_only": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Export read-only.",
			},
			"allowed_cidrs": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "Addresses or CIDR blocks inside the project's networks that may mount the share (at most 32); " +
					"left out — every network of the project.",
				Validators:    []validator.Set{setvalidator.SizeAtMost(32)},
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"quota_bytes": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(0),
				MarkdownDescription: "Size the share is expected to stay within, bytes (0 — none). Counted, not enforced.",
			},
			"keep_data_on_destroy": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Leave the share's files on the server when the share is deleted.",
			},
			"export_path":   schema.StringAttribute{Computed: true, MarkdownDescription: "Export path clients mount."},
			"mount_command": schema.StringAttribute{Computed: true, MarkdownDescription: "Command that mounts the share."},
			"fstab":         schema.StringAttribute{Computed: true, MarkdownDescription: "`/etc/fstab` line of the share."},
			"status":        schema.StringAttribute{Computed: true, MarkdownDescription: "`pending`, `active`, `full`, `degraded` or `removing`."},
		},
	}
}

func (r *nfsShareResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <server id>/<share id> or <project id>/<server id>/<share id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

// normalizeCIDRs is how the platform stores share sources: masked blocks,
// addresses as /32, sorted.
func normalizeCIDRs(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if ip := net.ParseIP(v); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			v = fmt.Sprintf("%s/%d", ip.String(), bits)
		}
		if _, n, err := net.ParseCIDR(v); err == nil {
			v = n.String()
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func (m *nfsShareModel) input(ctx context.Context, diags *diag.Diagnostics) client.NFSShareInput {
	mode := "rw"
	if m.ReadOnly.ValueBool() {
		mode = "ro"
	}
	var cidrs []string
	if !m.AllowedCIDRs.IsUnknown() {
		cidrs = listStrings(ctx, m.AllowedCIDRs, diags)
	}
	return client.NFSShareInput{Name: m.Name.ValueString(), NFSVersion: m.NFSVersion.ValueString(), Squash: m.Squash.ValueString(),
		AccessMode: mode, AllowedCIDRs: cidrs, QuotaBytes: m.QuotaBytes.ValueInt64()}
}

func (m *nfsShareModel) fill(ctx context.Context, s client.NFSShare) {
	m.ID = types.StringValue(s.ID)
	m.Name = types.StringValue(s.Name)
	m.NFSVersion = types.StringValue(s.NFSVersion)
	m.Squash = types.StringValue(s.Squash)
	m.ReadOnly = types.BoolValue(s.AccessMode == "ro")
	configured := listStrings(ctx, m.AllowedCIDRs, nil)
	if m.AllowedCIDRs.IsUnknown() || strings.Join(normalizeCIDRs(configured), ",") != strings.Join(normalizeCIDRs(s.AllowedCIDRs), ",") {
		m.AllowedCIDRs = stringSet(s.AllowedCIDRs)
	}
	m.QuotaBytes = types.Int64Value(int64(s.QuotaBytes))
	path := s.Pseudo
	if path == "" {
		path = s.Path
	}
	m.Path = types.StringValue(path)
	m.Status = types.StringValue(s.Status)
}

func (r *nfsShareResource) settle(ctx context.Context, project, server string) error {
	read := (&nfsServerResource{base: r.base}).reader(project, server)
	return waitManagedOp(ctx, read)
}

func (r *nfsShareResource) mount(ctx context.Context, project string, m *nfsShareModel) {
	if mnt, err := r.client.GetNFSMount(ctx, project, m.ServerID.ValueString(), m.ID.ValueString()); err == nil {
		m.MountCommand, m.Fstab = types.StringValue(mnt.Command), types.StringValue(mnt.Fstab)
	}
	if m.MountCommand.IsUnknown() || m.MountCommand.IsNull() {
		m.MountCommand = types.StringValue("")
	}
	if m.Fstab.IsUnknown() || m.Fstab.IsNull() {
		m.Fstab = types.StringValue("")
	}
}

func (r *nfsShareResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan nfsShareModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 20*time.Minute)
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
	server := plan.ServerID.ValueString()
	s, _, err := r.client.CreateNFSShare(ctx, project, server, plan.input(ctx, &resp.Diagnostics))
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the NFS share", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(ctx, s)
	plan.MountCommand, plan.Fstab = types.StringValue(""), types.StringValue("")
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if err := r.settle(ctx, project, server); err != nil {
		addError(&resp.Diagnostics, "The NFS share was not exported", err)
		return
	}
	if cur, err := r.client.GetNFSShare(ctx, project, server, s.ID); err == nil {
		plan.fill(ctx, cur)
	}
	r.mount(ctx, project, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *nfsShareResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state nfsShareModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	s, err := r.client.GetNFSShare(ctx, project, state.ServerID.ValueString(), state.ID.ValueString())
	if client.IsNotFound(err) || err == nil && s.Status == "removing" {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the NFS share", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(ctx, s)
	if state.MountCommand.ValueString() == "" {
		r.mount(ctx, project, &state)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *nfsShareResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state nfsShareModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, server, id := state.ProjectID.ValueString(), state.ServerID.ValueString(), state.ID.ValueString()
	if err := r.client.UpdateNFSShare(ctx, project, server, id, plan.input(ctx, &resp.Diagnostics)); err != nil {
		addError(&resp.Diagnostics, "Cannot change the NFS share", err)
		return
	}
	if err := r.settle(ctx, project, server); err != nil {
		addError(&resp.Diagnostics, "The NFS share change did not finish", err)
		return
	}
	s, err := r.client.GetNFSShare(ctx, project, server, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the NFS share", err)
		return
	}
	plan.ID, plan.ProjectID, plan.MountCommand, plan.Fstab = state.ID, state.ProjectID, state.MountCommand, state.Fstab
	plan.fill(ctx, s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *nfsShareResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state nfsShareModel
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
	project, server, id := state.ProjectID.ValueString(), state.ServerID.ValueString(), state.ID.ValueString()
	err := r.client.DeleteNFSShare(ctx, project, server, id, state.KeepData.ValueBool())
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot delete the NFS share", err)
		return
	}
	err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		_, err := r.client.GetNFSShare(ctx, project, server, id)
		if client.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		addError(&resp.Diagnostics, "The NFS share was not removed in time", err)
	}
}

// ---------------------------------------------------------------- Vault

type vaultClusterResource struct{ base }

type vaultClusterModel struct {
	ID              types.String   `tfsdk:"id"`
	ProjectID       types.String   `tfsdk:"project_id"`
	Name            types.String   `tfsdk:"name"`
	TariffID        types.String   `tfsdk:"tariff_id"`
	Location        types.String   `tfsdk:"location"`
	Nodes           types.Int64    `tfsdk:"nodes"`
	Version         types.String   `tfsdk:"version"`
	CPUShare        types.Int64    `tfsdk:"cpu_share"`
	RevealRootToken types.Bool     `tfsdk:"reveal_root_token"`
	RootToken       types.String   `tfsdk:"root_token"`
	Status          types.String   `tfsdk:"status"`
	APIAddress      types.String   `tfsdk:"api_address"`
	CACert          types.String   `tfsdk:"ca_cert"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

func (r *vaultClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vault_cluster"
}

func (r *vaultClusterResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A managed secrets store (OpenBao, the open-source Vault) in the project's private network, " +
			"unsealed automatically by the platform.\n\n" +
			"In place: a newer `version` and `cpu_share`. The node count and the tariff are fixed: changing them creates a new cluster.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Cluster id (`vault-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Cluster name: 3–32 lowercase letters, digits and `-`, unique in the project.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: replace,
			},
			"tariff_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Vault tariff (`service = \"vault\"`). Changing it creates a new cluster.",
				PlanModifiers: replace,
			},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")},
			},
			"nodes": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "1, 3, 5 or 7 nodes (default — the tariff's). Changing it creates a new cluster.",
				Validators: []validator.Int64{int64validator.OneOf(1, 3, 5, 7)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIf(int64StateKnown,
					"Changing it creates a new cluster.", "Changing it creates a new cluster.")},
			},
			"version": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "OpenBao version (default — the latest). A newer one is applied in place.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share, 10–100 % (default 100).",
				Validators:    []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"reveal_root_token": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Read the initial root token into `root_token` when the cluster is made (it is shown for a day). " +
					"The token then lives in the Terraform state: protect it.",
			},
			"root_token": schema.StringAttribute{
				Computed: true, Sensitive: true, MarkdownDescription: "Initial root token (with `reveal_root_token`).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"status":      schema.StringAttribute{Computed: true, MarkdownDescription: "`provisioning`, `ready`, `degraded`, `sealed`, `offline`, `failed` or `deleting`."},
			"api_address": schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the API (`https://…:8200`; follows the leader)."},
			"ca_cert":     computedString("CA certificate of the API (PEM)."),
		},
	}
}

func (r *vaultClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("cluster")(ctx, req, resp)
}

func (m *vaultClusterModel) fill(c client.VaultCluster) {
	m.ID = types.StringValue(c.ID)
	m.Name = types.StringValue(c.Name)
	m.Version = types.StringValue(c.Version)
	m.Status = types.StringValue(c.Status)
	m.APIAddress = types.StringValue(c.APIAddress)
	m.CACert = types.StringValue(c.CACert)
	if c.DesiredNodes > 0 {
		m.Nodes = types.Int64Value(int64(c.DesiredNodes))
	}
	if m.Location.IsUnknown() {
		m.Location = types.StringNull()
	}
}

func (r *vaultClusterResource) reader(project, id string) func(context.Context) (managedState, error) {
	return func(ctx context.Context) (managedState, error) {
		d, err := r.client.GetVaultCluster(ctx, project, id)
		if err != nil {
			return managedState{}, err
		}
		return managedState{status: d.Cluster.Status, message: d.Cluster.StatusMessage, op: d.Operation}, nil
	}
}

func (r *vaultClusterResource) refresh(ctx context.Context, project string, m *vaultClusterModel, diags *diag.Diagnostics) bool {
	d, err := r.client.GetVaultCluster(ctx, project, m.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		addError(diags, "Cannot read the Vault cluster", err)
		return true
	}
	m.fill(d.Cluster)
	if share, err := r.client.GetManagedCPUShare(ctx, project, "vault", m.ID.ValueString(), ""); err == nil && share.CPUShare > 0 {
		m.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if m.CPUShare.IsUnknown() || m.CPUShare.IsNull() {
		m.CPUShare = types.Int64Value(100)
	}
	return true
}

func (r *vaultClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vaultClusterModel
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
	putInt(body, "nodes", plan.Nodes)
	putInt(body, "cpu_share", plan.CPUShare)
	raw, err := r.client.OrderManaged(ctx, project, "vault", body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the Vault cluster", err)
		return
	}
	var created client.VaultDetail
	if err := json.Unmarshal(raw, &created); err != nil || created.Cluster.ID == "" {
		addError(&resp.Diagnostics, "Cannot create the Vault cluster", fmt.Errorf("the answer names no cluster: %v", err))
		return
	}
	id := created.Cluster.ID
	plan.ProjectID = types.StringValue(project)
	plan.RootToken = types.StringValue("")
	plan.fill(created.Cluster)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = types.Int64Value(100)
	}
	if plan.Nodes.IsUnknown() {
		plan.Nodes = types.Int64Null()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if err := waitManagedUp(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The Vault cluster did not become ready", err)
		return
	}
	if plan.RevealRootToken.ValueBool() {
		if rv, err := r.client.GetVaultReveal(ctx, project, id); err == nil {
			plan.RootToken = types.StringValue(rv.RootToken)
		} else {
			resp.Diagnostics.AddWarning("The root token was not read", err.Error())
		}
	}
	r.refresh(ctx, project, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vaultClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vaultClusterModel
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
	if state.RootToken.IsNull() || state.RootToken.IsUnknown() {
		state.RootToken = types.StringValue("")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vaultClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vaultClusterModel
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
		if err := r.client.UpgradeVaultCluster(ctx, project, id, plan.Version.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot upgrade the Vault cluster", err)
			return
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The upgrade did not finish", err)
			return
		}
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) {
		if err := r.client.SetManagedCPUShare(ctx, project, "vault", id, "", int(plan.CPUShare.ValueInt64())); err != nil {
			addError(&resp.Diagnostics, "Cannot change the CPU share of the Vault cluster", err)
			return
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The CPU share change did not finish", err)
			return
		}
	}
	plan.ID, plan.ProjectID, plan.RootToken = state.ID, state.ProjectID, state.RootToken
	if !r.refresh(ctx, project, &plan, &resp.Diagnostics) {
		addError(&resp.Diagnostics, "The Vault cluster is gone", fmt.Errorf("cluster %s", id))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *vaultClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vaultClusterModel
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
	if err := r.client.DeleteVaultCluster(ctx, project, id); err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the Vault cluster", err)
		return
	}
	if err := waitManagedGone(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The Vault cluster was not deleted in time", err)
	}
}
