package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() { registerResource(newVPSDiskResource) }

type vpsDiskResource struct{ base }

func newVPSDiskResource() resource.Resource { return &vpsDiskResource{} }

type vpsDiskModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	VPSID     types.String `tfsdk:"vps_id"`
	SizeGB    types.Int64  `tfsdk:"size_gb"`
	Key       types.String `tfsdk:"key"`
	Media     types.String `tfsdk:"media"`
}

func (r *vpsDiskResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vps_disk"
}

func (r *vpsDiskResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An extra disk of a server, billed by the GB per hour. The disk is attached to the server " +
			"(format and mount it inside the system).\n\n" +
			"A bigger `size_gb` grows the disk in place; disks never shrink, so a smaller size replaces the disk " +
			"**and erases its data**. Deleting the resource removes the disk with its data.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("`<vps_id>/<key>`."),
			"project_id": projectAttribute(),
			"vps_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Id of the `piratetm_vps` the disk belongs to.",
				Validators:          []validator.String{stringvalidator.RegexMatches(numericID, "must be a numeric server id")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"size_gb": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "Size, 1–10000 GB. Grows in place; a smaller size replaces the disk.",
				Validators:          []validator.Int64{int64validator.Between(1, 10000)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplaceIf(shrinks,
					"A smaller disk replaces the disk and erases its data.", "A smaller disk replaces the disk and erases its data.")},
			},
			"key":   computedString("Key of the disk on the server (e.g. `scsi1`)."),
			"media": computedString("Media of the disk (`nvme`, `ssd`, `hdd`)."),
		},
	}
}

// shrinks: a disk asked smaller than it is must be made anew.
func shrinks(_ context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() && !req.PlanValue.IsUnknown() && req.PlanValue.ValueInt64() < req.StateValue.ValueInt64()
}

func (r *vpsDiskResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <server id>/<disk key> or <project id>/<server id>/<disk key>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0]+"/"+parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vps_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (m *vpsDiskModel) fill(d client.Disk) {
	m.ID = types.StringValue(m.VPSID.ValueString() + "/" + d.Key)
	m.Key = types.StringValue(d.Key)
	m.SizeGB = types.Int64Value(int64(d.SizeGB))
	m.Media = types.StringValue(d.Media)
}

func (r *vpsDiskResource) find(ctx context.Context, project, vps, key string) (client.Disk, error) {
	disks, err := r.client.ListDisks(ctx, project, vps)
	if err != nil {
		return client.Disk{}, err
	}
	for _, d := range disks {
		if d.Key == key {
			return d, nil
		}
	}
	return client.Disk{}, &client.Error{StatusCode: 404, Code: "disk_not_found", Message: "no such disk on the server"}
}

func (r *vpsDiskResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpsDiskModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	d, err := r.client.AddDisk(ctx, project, plan.VPSID.ValueString(), int(plan.SizeGB.ValueInt64()))
	if err != nil {
		addError(&resp.Diagnostics, "Cannot add the disk", err)
		return
	}
	if d.Key == "" {
		addError(&resp.Diagnostics, "Cannot add the disk", fmt.Errorf("the platform did not name the new disk"))
		return
	}
	plan.ProjectID = types.StringValue(project)
	size := plan.SizeGB
	plan.fill(d)
	if d.SizeGB == 0 {
		plan.SizeGB = size
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpsDiskResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpsDiskModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	d, err := r.find(ctx, project, state.VPSID.ValueString(), state.Key.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the disk", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(d)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpsDiskResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vpsDiskModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, vps, key := state.ProjectID.ValueString(), state.VPSID.ValueString(), state.Key.ValueString()
	if plan.SizeGB.ValueInt64() > state.SizeGB.ValueInt64() {
		if _, err := r.client.GrowDisk(ctx, project, vps, key, int(plan.SizeGB.ValueInt64())); err != nil {
			addError(&resp.Diagnostics, "Cannot grow the disk", err)
			return
		}
	}
	d, err := r.find(ctx, project, vps, key)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the disk", err)
		return
	}
	planned := plan.SizeGB.ValueInt64()
	plan.ProjectID, plan.VPSID = state.ProjectID, state.VPSID
	plan.fill(d)
	// The platform may report the new size a moment later.
	plan.SizeGB = types.Int64Value(max(int64(d.SizeGB), planned))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpsDiskResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpsDiskModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.RemoveDisk(ctx, state.ProjectID.ValueString(), state.VPSID.ValueString(), state.Key.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot remove the disk", err)
	}
}
