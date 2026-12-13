package provider

import (
	"context"
	"fmt"
	"strings"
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

func init() { registerResource(newVPSPublicIPResource) }

type vpsPublicIPResource struct{ base }

func newVPSPublicIPResource() resource.Resource { return &vpsPublicIPResource{} }

type vpsPublicIPModel struct {
	ID        types.String   `tfsdk:"id"`
	ProjectID types.String   `tfsdk:"project_id"`
	VPSID     types.String   `tfsdk:"vps_id"`
	Country   types.String   `tfsdk:"country"`
	Wait      types.Bool     `tfsdk:"wait"`
	Address   types.String   `tfsdk:"address"`
	Status    types.String   `tfsdk:"status"`
	Timeouts  timeouts.Value `tfsdk:"timeouts"`
}

func (r *vpsPublicIPResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vps_public_ip"
}

func (r *vpsPublicIPResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Delete: true})},
		MarkdownDescription: "A public IPv4 address of a country attached to a server. Each address is billed by the hour while it is attached.\n\n" +
			"A server gets addresses of the countries its location can lend (see the `piratetm_public_ip_countries` data source " +
			"with `vps_id`). Deleting the resource takes the address back: it may go to another customer.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("`<vps_id>/<address>`."),
			"project_id": projectAttribute(),
			"vps_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Id of the `piratetm_vps` the address is attached to.",
				Validators:          []validator.String{stringvalidator.RegexMatches(numericID, "must be a numeric server id")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"country": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Country of the address (ISO 3166 alpha-2, e.g. `DE`).",
				Validators:          []validator.String{stringvalidator.RegexMatches(countryCode, "must be a two-letter country code")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"wait": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "When no address of the country is free now, agree to wait for one (up to 12 hours) instead of failing. " +
					"Raise the create timeout accordingly. Only used when the address is requested.",
			},
			"address": computedString("The address."),
			"status":  schema.StringAttribute{Computed: true, MarkdownDescription: "`planned`, `applied` or `error`."},
		},
	}
}

func (r *vpsPublicIPResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <server id>/<address> or <project id>/<server id>/<address>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0]+"/"+parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vps_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("address"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

// assignment finds the address on the server ("" address — any new one of
// the country not in skip).
func (r *vpsPublicIPResource) assignment(ctx context.Context, project, vps, address, country string, skip map[string]bool) (client.PublicIPAssignment, bool, error) {
	list, err := r.client.ListPublicIPAssignments(ctx, project)
	if err != nil {
		return client.PublicIPAssignment{}, false, err
	}
	for _, a := range list {
		if a.VPSServerID.String() != vps || a.Address == "" {
			continue
		}
		if address != "" && a.Address == address {
			return a, true, nil
		}
		if address == "" && !skip[a.Address] && strings.EqualFold(a.Country, country) {
			return a, true, nil
		}
	}
	return client.PublicIPAssignment{}, false, nil
}

func (r *vpsPublicIPResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpsPublicIPModel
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
	vps, country := plan.VPSID.ValueString(), strings.ToUpper(plan.Country.ValueString())
	before := map[string]bool{}
	if list, err := r.client.ListPublicIPAssignments(ctx, project); err == nil {
		for _, a := range list {
			if a.VPSServerID.String() == vps {
				before[a.Address] = true
			}
		}
	}
	got, err := r.client.AddPublicIP(ctx, project, vps, country, plan.Wait.ValueBool())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot attach a public address", err)
		return
	}
	address := got.Address
	var cur client.PublicIPAssignment
	err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		a, ok, err := r.assignment(ctx, project, vps, address, country, before)
		if err != nil || !ok {
			return false, err
		}
		cur, address = a, a.Address
		switch a.Status {
		case "error":
			return false, fmt.Errorf("the address %s failed: %s", a.Address, a.Error)
		case "applied":
			return true, nil
		}
		return false, nil
	})
	if address != "" {
		plan.ID = types.StringValue(vps + "/" + address)
		plan.Address = types.StringValue(address)
		plan.ProjectID = types.StringValue(project)
		plan.Status = types.StringValue(cur.Status)
		if cur.Status == "" {
			plan.Status = types.StringValue(got.Status)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
	if err != nil {
		addError(&resp.Diagnostics, "The address was not attached in time", err)
	}
}

func (r *vpsPublicIPResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpsPublicIPModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	a, ok, err := r.assignment(ctx, project, state.VPSID.ValueString(), state.Address.ValueString(), "", nil)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the public addresses", err)
		return
	}
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.Status = types.StringValue(a.Status)
	if a.Country != "" && !strings.EqualFold(a.Country, state.Country.ValueString()) {
		state.Country = types.StringValue(strings.ToUpper(a.Country))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpsPublicIPResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vpsPublicIPModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	plan.ID, plan.Address, plan.Status, plan.ProjectID = state.ID, state.Address, state.Status, state.ProjectID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpsPublicIPResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpsPublicIPModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, vps, address := state.ProjectID.ValueString(), state.VPSID.ValueString(), state.Address.ValueString()
	if err := r.client.RemovePublicIP(ctx, project, vps, address); err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot take the address back", err)
		return
	}
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		_, ok, err := r.assignment(ctx, project, vps, address, "", nil)
		return !ok, err
	})
	if err != nil {
		addError(&resp.Diagnostics, "The address was not taken back in time", err)
	}
}
