package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() { registerResource(newProjectResource) }

type projectResource struct{ base }

func newProjectResource() resource.Resource { return &projectResource{} }

type projectModel struct {
	ID          types.String   `tfsdk:"id"`
	Name        types.String   `tfsdk:"name"`
	Description types.String   `tfsdk:"description"`
	Status      types.String   `tfsdk:"status"`
	Currency    types.String   `tfsdk:"currency"`
	Default     types.Bool     `tfsdk:"default"`
	CreatedAt   types.String   `tfsdk:"created_at"`
	Timeouts    timeouts.Value `tfsdk:"timeouts"`
}

func (r *projectResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (r *projectResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Delete: true})},
		MarkdownDescription: "A cloud project: an isolated set of resources with its own private network, team, limits and journal. " +
			"Every project of the account is paid from the account's balance.\n\n" +
			"A new project takes a few minutes to prepare. Only an empty project can be deleted: " +
			"delete its servers, clusters, buckets and addresses first (Terraform does this when they are managed in the same configuration).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Project id.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Project name, unique among the account's projects (1–60 characters).",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 60)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				MarkdownDescription: "Free-form description (at most 500 characters).",
				Validators:          []validator.String{stringvalidator.LengthAtMost(500)},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`bootstrapping`, `ready`, `suspended`, `deleting` or `failed`.",
			},
			"currency": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Currency the project is billed in (fixed at creation).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether this is the account's default project (the oldest live one).",
			},
			"created_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Creation time (RFC 3339).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *projectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (m *projectModel) fill(p client.Project) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	m.Description = types.StringValue(p.Description)
	m.Status = types.StringValue(p.Status)
	m.Currency = types.StringValue(p.Currency)
	m.Default = types.BoolValue(p.Default)
	if !p.CreatedAt.IsZero() {
		m.CreatedAt = types.StringValue(p.CreatedAt.UTC().Format(time.RFC3339))
	} else {
		m.CreatedAt = types.StringValue("")
	}
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectModel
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

	name, desc := plan.Name.ValueString(), plan.Description.ValueString()
	created, err := r.client.CreateProject(ctx, client.ProjectInput{Name: &name, Description: &desc})
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the project", err)
		return
	}
	plan.ID = types.StringValue(created.ID)
	// Saved at once: a failed wait leaves the project in the state (tainted).
	plan.fill(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)

	var ready client.Project
	err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		p, err := r.client.GetProject(ctx, created.ID)
		if err != nil {
			if client.IsNotFound(err) {
				return false, nil // not listed yet
			}
			return false, err
		}
		switch p.Status {
		case client.ProjectReady:
			ready = p
			return true, nil
		case client.ProjectFailed:
			return false, fmt.Errorf("the project failed to bootstrap: retry it in the customer area or contact support")
		}
		return false, nil
	})
	if err != nil {
		addError(&resp.Diagnostics, "The project did not become ready", err)
		return
	}
	plan.fill(ready)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.client.GetProject(ctx, state.ID.ValueString())
	if client.IsNotFound(err) || err == nil && (p.Status == client.ProjectDeleted || p.Status == client.ProjectDeleting) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the project", err)
		return
	}
	state.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.ProjectInput{}
	if !plan.Name.Equal(state.Name) {
		v := plan.Name.ValueString()
		in.Name = &v
	}
	if !plan.Description.Equal(state.Description) {
		v := plan.Description.ValueString()
		in.Description = &v
	}
	if in.Name != nil || in.Description != nil {
		if _, err := r.client.UpdateProject(ctx, state.ID.ValueString(), in); err != nil {
			addError(&resp.Diagnostics, "Cannot change the project", err)
			return
		}
	}
	p, err := r.client.GetProject(ctx, state.ID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the project", err)
		return
	}
	plan.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectModel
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
	id := state.ID.ValueString()
	if err := r.client.DeleteProject(ctx, id); err != nil {
		if client.IsNotFound(err) {
			return
		}
		if client.HasCode(err, "project_not_empty") {
			addError(&resp.Diagnostics, "The project is not empty",
				fmt.Errorf("%w\n\nDelete the resources still in the project first (the fields name what is left)", err))
			return
		}
		addError(&resp.Diagnostics, "Cannot delete the project", err)
		return
	}
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		p, err := r.client.GetProject(ctx, id)
		if client.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return p.Status == client.ProjectDeleted, nil
	})
	if err != nil {
		addError(&resp.Diagnostics, "The project was not deleted in time", err)
	}
}
