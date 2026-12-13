package provider

import (
	"context"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() { registerResource(newVPSBackupPolicyResource) }

type vpsBackupPolicyResource struct{ base }

func newVPSBackupPolicyResource() resource.Resource { return &vpsBackupPolicyResource{} }

type vpsBackupPolicyModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	VPSID     types.String `tfsdk:"vps_id"`
	Every     types.String `tfsdk:"every"`
	At        types.String `tfsdk:"at"`
	Weekdays  types.Set    `tfsdk:"weekdays"`
	Timezone  types.String `tfsdk:"timezone"`
	Keep      types.Int64  `tfsdk:"keep"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	NextRunAt types.String `tfsdk:"next_run_at"`
}

var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (r *vpsBackupPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vps_backup_policy"
}

func (r *vpsBackupPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The backup schedule of a server: full copies of its disks kept in object storage, billed by the GB. " +
			"One schedule per server.\n\n**Deleting the resource drops the schedule together with the copies already made.** " +
			"To pause backups but keep the copies, set `enabled = false`.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Same as `vps_id`."),
			"project_id": projectAttribute(),
			"vps_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Id of the `piratetm_vps` to back up.",
				Validators:          []validator.String{stringvalidator.RegexMatches(numericID, "must be a numeric server id")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"every": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "`daily` or `weekly`.",
				Validators:          []validator.String{stringvalidator.OneOf("daily", "weekly")},
			},
			"at": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Time of the copy, `HH:MM` in `timezone`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(clockTime, "use HH:MM")},
			},
			"weekdays": schema.SetAttribute{
				ElementType:         types.Int64Type,
				Optional:            true,
				MarkdownDescription: "Days of a weekly copy: 0 — Sunday … 6 — Saturday. Required when `every = \"weekly\"`.",
				Validators:          []validator.Set{setvalidator.ValueInt64sAre(int64validator.Between(0, 6))},
			},
			"timezone": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("UTC"),
				MarkdownDescription: "IANA time zone of `at` (default `UTC`), e.g. `Europe/Berlin`.",
			},
			"keep": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "How many last copies are kept (at least 1; the platform caps it).",
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
			"enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "Whether copies are made (default `true`).",
			},
			"next_run_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When the next copy is made."},
		},
	}
}

func (r *vpsBackupPolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg vpsBackupPolicyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Every.IsUnknown() || cfg.Weekdays.IsUnknown() {
		return
	}
	if cfg.Every.ValueString() == "weekly" && (cfg.Weekdays.IsNull() || len(cfg.Weekdays.Elements()) == 0) {
		resp.Diagnostics.AddAttributeError(path.Root("weekdays"), "weekdays is required", "A weekly schedule names its days.")
	}
}

func (r *vpsBackupPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <server id> or <project id>/<server id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vps_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (m *vpsBackupPolicyModel) input(ctx context.Context) client.BackupPolicyInput {
	in := client.BackupPolicyInput{Every: m.Every.ValueString(), At: m.At.ValueString(), Timezone: m.Timezone.ValueString(),
		Keep: int(m.Keep.ValueInt64()), Weekdays: []int{}}
	enabled := m.Enabled.ValueBool()
	in.Enabled = &enabled
	if !m.Weekdays.IsNull() && !m.Weekdays.IsUnknown() {
		var days []int64
		m.Weekdays.ElementsAs(ctx, &days, false)
		for _, d := range days {
			in.Weekdays = append(in.Weekdays, int(d))
		}
		slices.Sort(in.Weekdays)
	}
	return in
}

func (m *vpsBackupPolicyModel) fill(p client.BackupPolicy) {
	m.ID = m.VPSID
	m.Every = types.StringValue(p.Every)
	m.At = types.StringValue(p.At)
	if p.Timezone != "" {
		m.Timezone = types.StringValue(p.Timezone)
	}
	m.Keep = types.Int64Value(int64(p.Keep))
	m.Enabled = types.BoolValue(p.Enabled)
	m.NextRunAt = types.StringValue(p.NextRunAt)
	if len(p.Weekdays) > 0 || !m.Weekdays.IsNull() {
		elems := make([]attr.Value, 0, len(p.Weekdays))
		for _, d := range p.Weekdays {
			elems = append(elems, types.Int64Value(int64(d)))
		}
		if len(elems) == 0 && m.Every.ValueString() == "daily" {
			// A daily schedule keeps whatever days the configuration names.
			return
		}
		m.Weekdays = types.SetValueMust(types.Int64Type, elems)
	}
}

func (r *vpsBackupPolicyResource) save(ctx context.Context, plan *vpsBackupPolicyModel) error {
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		return err
	}
	p, err := r.client.SaveBackupPolicy(ctx, project, plan.VPSID.ValueString(), plan.input(ctx))
	if err != nil {
		return err
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(p)
	return nil
}

func (r *vpsBackupPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpsBackupPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, &plan); err != nil {
		addError(&resp.Diagnostics, "Cannot set the backup schedule", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpsBackupPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpsBackupPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	b, err := r.client.GetBackups(ctx, project, state.VPSID.ValueString())
	if client.IsNotFound(err) || err == nil && b.Policy == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the backup schedule", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(*b.Policy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpsBackupPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan vpsBackupPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, &plan); err != nil {
		addError(&resp.Diagnostics, "Cannot change the backup schedule", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpsBackupPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpsBackupPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteBackupPolicy(ctx, state.ProjectID.ValueString(), state.VPSID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot drop the backup schedule", err)
	}
}
