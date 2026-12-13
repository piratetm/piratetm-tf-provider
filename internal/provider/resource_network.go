package provider

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() { registerResource(newNetworkResource) }

type networkResource struct{ base }

func newNetworkResource() resource.Resource { return &networkResource{} }

type networkModel struct {
	ID        types.String   `tfsdk:"id"`
	ProjectID types.String   `tfsdk:"project_id"`
	Name      types.String   `tfsdk:"name"`
	Location  types.String   `tfsdk:"location"`
	CIDR      types.String   `tfsdk:"cidr"`
	Status    types.String   `tfsdk:"status"`
	Timeouts  timeouts.Value `tfsdk:"timeouts"`
}

var networkTitlePattern = regexp.MustCompile(`^[\p{L}\p{N} ._-]{1,40}$`)

// networkInUseGrace is how long a delete waits for servers deleted just
// before to leave the network.
var networkInUseGrace = 3 * time.Minute

func (r *networkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_network"
}

func (r *networkResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Delete: true})},
		MarkdownDescription: "A private network of a project in one location. Every project already has its own network " +
			"in each location (`default:<…>` ids, see the `piratetm_networks` data source); this resource adds more, " +
			"for example to keep the database tier apart from the web tier.\n\n" +
			"A network takes a couple of minutes to be made and a few minutes to be deleted. " +
			"It can only be deleted when no server sits on it.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Network id: pass it as `network_id` (or in `extra_network_ids`) of a `piratetm_vps`."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Network name, unique in the project: 1–40 letters, digits, spaces and `.` `_` `-`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(networkTitlePattern, "use 1–40 letters, digits, spaces and . _ -")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"location": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Location id (see the `piratetm_locations` data source).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"cidr":   computedString("Address block of the network (allocated by the platform)."),
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "`pending`, `creating`, `ready`, `failed` or `deleting`."},
		},
	}
}

func (r *networkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <network id> or <project id>/<network id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (m *networkModel) fill(n client.Network) {
	m.ID = types.StringValue(n.ID)
	m.Name = types.StringValue(n.Title)
	if len(n.Locations) > 0 {
		m.Location = types.StringValue(n.Locations[0].ID)
	}
	m.CIDR = types.StringValue(n.CIDR)
	m.Status = types.StringValue(n.Status)
}

func (r *networkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan networkModel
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
	n, err := r.client.CreateNetwork(ctx, project, client.NetworkInput{Title: plan.Name.ValueString(), Location: plan.Location.ValueString()})
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the network", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	location := plan.Location
	plan.fill(n)
	plan.Location = location
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)

	err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		cur, err := r.client.GetNetwork(ctx, project, n.ID)
		if err != nil {
			return false, err
		}
		n = cur
		switch cur.Status {
		case client.NetworkReady:
			return true, nil
		case client.NetworkFailed:
			return false, fmt.Errorf("the network failed: %s", cur.Error)
		}
		return false, nil
	})
	if err != nil {
		addError(&resp.Diagnostics, "The network did not become ready", err)
		return
	}
	plan.fill(n)
	plan.Location = location
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *networkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state networkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	n, err := r.client.GetNetwork(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) || err == nil && n.Status == client.NetworkDeleting {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the network", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(n)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *networkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// name and location require replacement; only timeouts change in place.
	var plan networkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *networkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state networkModel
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
	// Servers deleted just before may still be counted on the network for a
	// moment: network_in_use is retried for a few minutes, then reported.
	inUseCtx, stop := context.WithTimeout(ctx, networkInUseGrace)
	var lastErr error
	err := waitFor(inUseCtx, pollInterval, func(ctx context.Context) (bool, error) {
		err := r.client.DeleteNetwork(ctx, project, id)
		switch {
		case err == nil || client.IsNotFound(err):
			return true, nil
		case client.HasCode(err, "network_in_use"):
			lastErr = err
			return false, nil
		}
		return false, err
	})
	stop()
	if err == errWaitTimeout && lastErr != nil {
		err = fmt.Errorf("%w\n\nServers still sit on the network: delete them or move them to another network first", lastErr)
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot delete the network", err)
		return
	}
	err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		_, err := r.client.GetNetwork(ctx, project, id)
		if client.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		addError(&resp.Diagnostics, "The network was not deleted in time", err)
	}
}
