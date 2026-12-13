package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerResource(func() resource.Resource { return &firewallGroupResource{} })
	registerResource(func() resource.Resource { return &firewallRuleResource{} })
	registerResource(func() resource.Resource { return &firewallAttachmentResource{} })
	registerResource(func() resource.Resource { return &firewallPlacementResource{} })
}

// nsSettle waits for a queued firewall operation; nil op — nothing to wait for.
func (b *base) nsSettle(ctx context.Context, project string, op *client.NSOperation) (client.NSOperation, error) {
	if op == nil {
		return client.NSOperation{}, nil
	}
	var out client.NSOperation
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		cur, err := b.client.GetNSOperation(ctx, project, op.ID.String())
		if client.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		out = cur
		switch cur.Status {
		case client.OperationDone:
			return true, nil
		case client.OperationFailed:
			return false, fmt.Errorf("the firewall operation %s failed: %s", cur.Kind, cur.Error)
		}
		return false, nil
	})
	return out, err
}

// nsSettleWrite waits for a firewall write: its operation when queued, else
// — when the gateway stopped waiting while the platform goes on — until
// done reports the wanted state (or the wait runs out).
func (b *base) nsSettleWrite(ctx context.Context, project string, op *client.NSOperation, err error, done func(context.Context) (bool, error)) error {
	switch {
	case err == nil:
		_, err = b.nsSettle(ctx, project, op)
		return err
	case client.IsPendingWrite(err) && done != nil:
		return waitFor(ctx, pollInterval, done)
	}
	return err
}

func firewallImport(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <group id> or <project id>/<group id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

// ---------------------------------------------------------------- group

type firewallGroupResource struct{ base }

type firewallGroupModel struct {
	ID          types.String   `tfsdk:"id"`
	ProjectID   types.String   `tfsdk:"project_id"`
	Name        types.String   `tfsdk:"name"`
	Description types.String   `tfsdk:"description"`
	Location    types.String   `tfsdk:"location"`
	CanDeny     types.Bool     `tfsdk:"can_deny"`
	Timeouts    timeouts.Value `tfsdk:"timeouts"`
}

func (r *firewallGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_group"
}

func (r *firewallGroupResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A firewall group of a location: an ordered set of rules (`piratetm_firewall_rule`) applied to the servers bound " +
			"to it (`piratetm_firewall_attachment`, or `piratetm_firewall_placement` to follow networks or tags).\n\n" +
			"A server's firewall turns on with its first group and **drops whatever no rule allows**: add the rules before binding servers.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Group id (numeric)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Group name.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Description (defaults to the name).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"location": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Location id the group belongs to (its servers must be there).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown,
					"Changing it creates a new group.", "Changing it creates a new group.")},
			},
			"can_deny": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether rules may deny traffic in this location."},
		},
	}
}

func (r *firewallGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	firewallImport(ctx, req, resp)
}

func (m *firewallGroupModel) fill(g client.FirewallGroup) {
	m.ID = types.StringValue(g.ID.String())
	m.Name = types.StringValue(g.Name)
	m.Description = types.StringValue(g.Description)
	m.CanDeny = types.BoolValue(g.CanDeny)
}

func (r *firewallGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 10*time.Minute)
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
	// The groups there before: a create the gateway stopped waiting for is
	// found as the new group of its name, never made twice.
	before := map[string]bool{}
	if groups, err := r.client.ListFirewallGroups(ctx, project); err == nil {
		for _, g := range groups {
			before[g.ID.String()] = true
		}
	}
	name := plan.Name.ValueString()
	in := client.FirewallGroupInput{Name: name, Description: plan.Description.ValueString(), Location: plan.Location.ValueString()}
	g, op, err := r.client.CreateFirewallGroup(ctx, project, in)
	id := g.ID.String()
	switch {
	case err == nil && op != nil:
		done, werr := r.nsSettle(ctx, project, op)
		if werr != nil {
			addError(&resp.Diagnostics, "The firewall group was not created", werr)
			return
		}
		id = done.GroupID.String()
	case client.IsPendingWrite(err):
		werr := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
			groups, err := r.client.ListFirewallGroups(ctx, project)
			if err != nil {
				return false, err
			}
			for _, g := range groups {
				if !before[g.ID.String()] && g.Name == name {
					id = g.ID.String()
					return true, nil
				}
			}
			return false, nil
		})
		if werr != nil {
			addError(&resp.Diagnostics, "The firewall group was not created in time", errors.Join(err, werr))
			return
		}
	case err != nil:
		addError(&resp.Diagnostics, "Cannot create the firewall group", err)
		return
	}
	cur, err := r.client.GetFirewallGroup(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the new firewall group", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(cur)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *firewallGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	g, err := r.client.GetFirewallGroup(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the firewall group", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(g)
	if state.Location.IsNull() && len(g.Locations) == 1 {
		state.Location = types.StringValue(g.Locations[0].ID)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *firewallGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state firewallGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	name := plan.Name.ValueString()
	desc := plan.Description.ValueString() // "" — the platform uses the name
	if !plan.Name.Equal(state.Name) || !plan.Description.Equal(state.Description) {
		op, err := r.client.UpdateFirewallGroup(ctx, project, id, client.FirewallGroupInput{Name: name, Description: desc})
		err = r.nsSettleWrite(ctx, project, op, err, func(ctx context.Context) (bool, error) {
			g, err := r.client.GetFirewallGroup(ctx, project, id)
			return err == nil && g.Name == name, err
		})
		if err != nil {
			addError(&resp.Diagnostics, "Cannot change the firewall group", err)
			return
		}
	}
	g, err := r.client.GetFirewallGroup(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the firewall group", err)
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.fill(g)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *firewallGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallGroupModel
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
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	gone := func(ctx context.Context) (bool, error) {
		_, err := r.client.GetFirewallGroup(ctx, project, id)
		if client.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}
	op, err := r.client.DeleteFirewallGroup(ctx, project, id)
	if client.IsNotFound(err) {
		return
	}
	if err = r.nsSettleWrite(ctx, project, op, err, gone); err == nil {
		err = waitFor(ctx, pollInterval, gone)
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot delete the firewall group", err)
	}
}

// ---------------------------------------------------------------- rule

type firewallRuleResource struct{ base }

type firewallRuleModel struct {
	ID            types.String   `tfsdk:"id"`
	ProjectID     types.String   `tfsdk:"project_id"`
	GroupID       types.String   `tfsdk:"group_id"`
	Name          types.String   `tfsdk:"name"`
	Description   types.String   `tfsdk:"description"`
	Direction     types.String   `tfsdk:"direction"`
	Protocol      types.String   `tfsdk:"protocol"`
	Action        types.String   `tfsdk:"action"`
	PortFrom      types.Int64    `tfsdk:"port_from"`
	PortTo        types.Int64    `tfsdk:"port_to"`
	Addresses     types.Set      `tfsdk:"addresses"`
	AccessListIDs types.Set      `tfsdk:"access_list_ids"`
	Tags          types.Set      `tfsdk:"tags"`
	Enabled       types.Bool     `tfsdk:"enabled"`
	Position      types.Int64    `tfsdk:"position"`
	State         types.String   `tfsdk:"state"`
	ApplyError    types.String   `tfsdk:"apply_error"`
	Timeouts      timeouts.Value `tfsdk:"timeouts"`
}

func (r *firewallRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_rule"
}

func (r *firewallRuleResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A rule of a firewall group. Rules are checked in order and the first match decides: " +
			"a new `deny` rule goes to the top, a new `allow` rule to the bottom.\n\n" +
			"The peers of the rule (sources of an ingress rule, destinations of an egress rule) are `addresses`, " +
			"`access_list_ids` and `tags`; with none of them the rule matches any address.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Rule id (numeric)."),
			"project_id": projectAttribute(),
			"group_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Id of the `piratetm_firewall_group`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Rule name.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				MarkdownDescription: "Description.",
			},
			"direction": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("ingress"),
				MarkdownDescription: "`ingress` (default, traffic to the servers) or `egress` (traffic from them).",
				Validators:          []validator.String{stringvalidator.OneOf("ingress", "egress")},
			},
			"protocol": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "`tcp`, `udp`, `icmp` or `all`.",
				Validators:          []validator.String{stringvalidator.OneOf("tcp", "udp", "icmp", "all")},
			},
			"action": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("allow"),
				MarkdownDescription: "`allow` (default) or `deny`.",
				Validators:          []validator.String{stringvalidator.OneOf("allow", "deny")},
			},
			"port_from": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "First port (tcp and udp only); left out — every port.",
				Validators:          []validator.Int64{int64validator.Between(1, 65535)},
			},
			"port_to": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "Last port of a range; left out — the single port `port_from`.",
				Validators:          []validator.Int64{int64validator.Between(1, 65535)},
			},
			"addresses": schema.SetAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "IP addresses, CIDR blocks or ranges `a-b` (at most 200).",
				Validators:          []validator.Set{setvalidator.SizeAtMost(200)},
			},
			"access_list_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "Ids of `piratetm_access_list` resources (their addresses and networks).",
				Validators:          []validator.Set{setvalidator.SizeAtMost(200)},
			},
			"tags": schema.SetAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "Server tags: the addresses of the project's servers carrying them.",
				Validators:          []validator.Set{setvalidator.SizeAtMost(200)},
			},
			"enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "Whether the rule is in force (default `true`).",
			},
			"position":    schema.Int64Attribute{Computed: true, MarkdownDescription: "Place of the rule in the group (1 — checked first)."},
			"state":       schema.StringAttribute{Computed: true, MarkdownDescription: "`applied`, `pending`, `failed` or `disabled`."},
			"apply_error": schema.StringAttribute{Computed: true, MarkdownDescription: "Why the rule is not applied, when it failed."},
		},
	}
}

func (r *firewallRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg firewallRuleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	proto := cfg.Protocol.ValueString()
	if (proto == "icmp" || proto == "all") && (!cfg.PortFrom.IsNull() || !cfg.PortTo.IsNull()) {
		resp.Diagnostics.AddAttributeError(path.Root("port_from"), "Ports need tcp or udp", "A rule of protocol "+proto+" matches every port.")
	}
	if cfg.PortFrom.IsNull() && !cfg.PortTo.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("port_from"), "port_from is required", "A range starts at port_from.")
	}
	if !cfg.PortFrom.IsNull() && !cfg.PortTo.IsNull() && !cfg.PortFrom.IsUnknown() && !cfg.PortTo.IsUnknown() &&
		cfg.PortTo.ValueInt64() < cfg.PortFrom.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("port_to"), "Invalid port range", "port_to must not be below port_from.")
	}
}

func (r *firewallRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <group id>/<rule id> or <project id>/<group id>/<rule id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("group_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (m *firewallRuleModel) input(ctx context.Context, diags *diag.Diagnostics) client.FirewallRuleInput {
	in := client.FirewallRuleInput{Name: m.Name.ValueString(), Description: m.Description.ValueString(),
		Direction: m.Direction.ValueString(), Protocol: m.Protocol.ValueString(), Action: m.Action.ValueString(),
		Targets: client.FirewallTargets{Addresses: listStrings(ctx, m.Addresses, diags),
			ListIDs: listStrings(ctx, m.AccessListIDs, diags), StolopsTags: listStrings(ctx, m.Tags, diags)}}
	if !m.PortFrom.IsNull() && !m.PortFrom.IsUnknown() {
		from := int(m.PortFrom.ValueInt64())
		in.PortFrom = &from
		to := from
		if !m.PortTo.IsNull() && !m.PortTo.IsUnknown() {
			to = int(m.PortTo.ValueInt64())
		}
		in.PortTo = &to
	}
	return in
}

func (m *firewallRuleModel) fill(rule client.FirewallRule) {
	m.ID = types.StringValue(rule.ID.String())
	m.Name = types.StringValue(rule.Name)
	m.Description = types.StringValue(rule.Description)
	m.Direction = types.StringValue(strings.ToLower(rule.Direction))
	m.Protocol = types.StringValue(strings.ToLower(rule.Protocol))
	m.Action = types.StringValue(strings.ToLower(rule.Action))
	switch {
	case rule.PortFrom == nil:
		m.PortFrom, m.PortTo = types.Int64Null(), types.Int64Null()
	default:
		m.PortFrom = types.Int64Value(int64(*rule.PortFrom))
		// A single port is configured without port_to.
		if rule.PortTo != nil && (*rule.PortTo != *rule.PortFrom || !m.PortTo.IsNull()) {
			m.PortTo = types.Int64Value(int64(*rule.PortTo))
		}
	}
	m.Addresses = keepSetShape(m.Addresses, rule.Targets.Addresses)
	m.AccessListIDs = keepSetShape(m.AccessListIDs, rule.Targets.ListIDs)
	m.Tags = keepSetShape(m.Tags, rule.Targets.StolopsTags)
	m.Enabled = types.BoolValue(rule.Enabled)
	m.Position = types.Int64Value(int64(rule.Position))
	m.State = types.StringValue(rule.State())
	m.ApplyError = types.StringValue(rule.ApplyError)
}

// keepSetShape returns the values as a set, null when the configuration left
// the set out and nothing is there.
func keepSetShape(prior types.Set, values []string) types.Set {
	if len(values) == 0 && (prior.IsNull() || prior.IsUnknown()) {
		return types.SetNull(types.StringType)
	}
	return stringSet(values)
}

func (r *firewallRuleResource) find(ctx context.Context, project, group, id string) (client.FirewallRule, error) {
	g, err := r.client.GetFirewallGroup(ctx, project, group)
	if err != nil {
		return client.FirewallRule{}, err
	}
	for _, rule := range g.Rules {
		if rule.ID.String() == id {
			return rule, nil
		}
	}
	return client.FirewallRule{}, &client.Error{StatusCode: 404, Code: "resource_not_found", Message: "no such firewall rule"}
}

func (r *firewallRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 10*time.Minute)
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
	group := plan.GroupID.ValueString()
	in := plan.input(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	before := map[string]bool{}
	if g, err := r.client.GetFirewallGroup(ctx, project, group); err == nil {
		for _, rule := range g.Rules {
			before[rule.ID.String()] = true
		}
	}
	rule, op, err := r.client.CreateFirewallRule(ctx, project, group, in)
	id := rule.ID.String()
	switch {
	case err == nil && op != nil:
		done, werr := r.nsSettle(ctx, project, op)
		if werr != nil {
			addError(&resp.Diagnostics, "The firewall rule was not created", werr)
			return
		}
		id = done.RuleID.String()
	case client.IsPendingWrite(err):
		werr := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
			g, err := r.client.GetFirewallGroup(ctx, project, group)
			if err != nil {
				return false, err
			}
			for _, rule := range g.Rules {
				if !before[rule.ID.String()] && rule.Name == in.Name {
					id = rule.ID.String()
					return true, nil
				}
			}
			return false, nil
		})
		if werr != nil {
			addError(&resp.Diagnostics, "The firewall rule was not created in time", errors.Join(err, werr))
			return
		}
	case err != nil:
		addError(&resp.Diagnostics, "Cannot create the firewall rule", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.ID = types.StringValue(id)
	if !plan.Enabled.ValueBool() {
		op, err := r.client.SetFirewallRuleEnabled(ctx, project, id, false)
		if err = r.nsSettleWrite(ctx, project, op, err, r.enabledIs(project, group, id, false)); err != nil {
			addError(&resp.Diagnostics, "The rule was created but not disabled", err)
		}
	}
	cur, err := r.find(ctx, project, group, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the new firewall rule", err)
		return
	}
	plan.fill(cur)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallRuleResource) enabledIs(project, group, id string, want bool) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		rule, err := r.find(ctx, project, group, id)
		return err == nil && rule.Enabled == want, err
	}
}

func (r *firewallRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	rule, err := r.find(ctx, project, state.GroupID.ValueString(), state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the firewall rule", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(rule)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *firewallRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state firewallRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, group, id := state.ProjectID.ValueString(), state.GroupID.ValueString(), state.ID.ValueString()
	in := plan.input(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !slices.Equal(fieldsOf(plan), fieldsOf(state)) || !plan.Addresses.Equal(state.Addresses) ||
		!plan.AccessListIDs.Equal(state.AccessListIDs) || !plan.Tags.Equal(state.Tags) {
		op, err := r.client.UpdateFirewallRule(ctx, project, id, in)
		if err = r.nsSettleWrite(ctx, project, op, err, func(ctx context.Context) (bool, error) {
			rule, err := r.find(ctx, project, group, id)
			return err == nil && rule.Name == in.Name && rule.Protocol == in.Protocol, err
		}); err != nil {
			addError(&resp.Diagnostics, "Cannot change the firewall rule", err)
			return
		}
	}
	if !plan.Enabled.Equal(state.Enabled) {
		want := plan.Enabled.ValueBool()
		op, err := r.client.SetFirewallRuleEnabled(ctx, project, id, want)
		if err = r.nsSettleWrite(ctx, project, op, err, r.enabledIs(project, group, id, want)); err != nil {
			addError(&resp.Diagnostics, "Cannot turn the firewall rule on or off", err)
			return
		}
	}
	cur, err := r.find(ctx, project, group, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the firewall rule", err)
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.fill(cur)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// fieldsOf are a rule's scalar arguments, compared to decide an update.
func fieldsOf(m firewallRuleModel) []string {
	return []string{m.Name.ValueString(), m.Description.ValueString(), m.Direction.ValueString(), m.Protocol.ValueString(),
		m.Action.ValueString(), m.PortFrom.String(), m.PortTo.String()}
}

func (r *firewallRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallRuleModel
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
	project, group, id := state.ProjectID.ValueString(), state.GroupID.ValueString(), state.ID.ValueString()
	op, err := r.client.DeleteFirewallRule(ctx, project, id)
	if client.IsNotFound(err) {
		return
	}
	err = r.nsSettleWrite(ctx, project, op, err, func(ctx context.Context) (bool, error) {
		_, err := r.find(ctx, project, group, id)
		if client.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		addError(&resp.Diagnostics, "Cannot delete the firewall rule", err)
	}
}

// ---------------------------------------------------------------- attachment

type firewallAttachmentResource struct{ base }

type firewallAttachmentModel struct {
	ID        types.String   `tfsdk:"id"`
	ProjectID types.String   `tfsdk:"project_id"`
	GroupID   types.String   `tfsdk:"group_id"`
	VPSID     types.String   `tfsdk:"vps_id"`
	ServerID  types.String   `tfsdk:"server_id"`
	Timeouts  timeouts.Value `tfsdk:"timeouts"`
}

func (r *firewallAttachmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_attachment"
}

func (r *firewallAttachmentResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Delete: true})},
		MarkdownDescription: "Binds a server to a firewall group: the group's rules apply to it. A server may be in several groups.\n\n" +
			"Do not combine attachments with a `piratetm_firewall_placement` of the same group: a placement detaches the servers it does not select.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("`<group_id>/<vps_id>`."),
			"project_id": projectAttribute(),
			"group_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_firewall_group`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"vps_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_vps`.",
				Validators:    []validator.String{stringvalidator.RegexMatches(numericID, "must be a numeric server id")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": computedString("Stable key of the server on the platform."),
		},
	}
}

func (r *firewallAttachmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <group id>/<server id> or <project id>/<group id>/<server id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0]+"/"+parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("group_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vps_id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func (r *firewallAttachmentResource) attached(ctx context.Context, project, group, serverID string) (bool, error) {
	g, err := r.client.GetFirewallGroup(ctx, project, group)
	if err != nil {
		return false, err
	}
	for _, a := range g.Attachments {
		if a.ResourceID == serverID {
			return true, nil
		}
	}
	return false, nil
}

func (r *firewallAttachmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 10*time.Minute)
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
	v, err := r.client.GetVPS(ctx, project, plan.VPSID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the server", err)
		return
	}
	group := plan.GroupID.ValueString()
	op, err := r.client.AttachFirewallGroup(ctx, project, group, v.ServerID)
	if err = r.nsSettleWrite(ctx, project, op, err, func(ctx context.Context) (bool, error) {
		return r.attached(ctx, project, group, v.ServerID)
	}); err != nil {
		addError(&resp.Diagnostics, "Cannot attach the server to the firewall group", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.ServerID = types.StringValue(v.ServerID)
	plan.ID = types.StringValue(group + "/" + plan.VPSID.ValueString())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallAttachmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	serverID := state.ServerID.ValueString()
	if serverID == "" {
		v, err := r.client.GetVPS(ctx, project, state.VPSID.ValueString())
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		if err != nil {
			addError(&resp.Diagnostics, "Cannot read the server", err)
			return
		}
		serverID = v.ServerID
	}
	ok, err := r.attached(ctx, project, state.GroupID.ValueString(), serverID)
	if client.IsNotFound(err) || err == nil && !ok {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the firewall group", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.ServerID = types.StringValue(serverID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *firewallAttachmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan firewallAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallAttachmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallAttachmentModel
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
	project, group, serverID := state.ProjectID.ValueString(), state.GroupID.ValueString(), state.ServerID.ValueString()
	op, err := r.client.DetachFirewallGroup(ctx, project, group, serverID)
	if client.IsNotFound(err) {
		return
	}
	if err = r.nsSettleWrite(ctx, project, op, err, func(ctx context.Context) (bool, error) {
		ok, err := r.attached(ctx, project, group, serverID)
		if client.IsNotFound(err) {
			return true, nil
		}
		return !ok, err
	}); err != nil {
		addError(&resp.Diagnostics, "Cannot detach the server from the firewall group", err)
	}
}

// ---------------------------------------------------------------- placement

type firewallPlacementResource struct{ base }

type firewallPlacementModel struct {
	ID                types.String   `tfsdk:"id"`
	ProjectID         types.String   `tfsdk:"project_id"`
	GroupID           types.String   `tfsdk:"group_id"`
	AllServers        types.Bool     `tfsdk:"all_servers"`
	NetworkIDs        types.Set      `tfsdk:"network_ids"`
	Tags              types.Set      `tfsdk:"tags"`
	ExcludeNetworkIDs types.Set      `tfsdk:"exclude_network_ids"`
	ExcludeTags       types.Set      `tfsdk:"exclude_tags"`
	Timeouts          timeouts.Value `tfsdk:"timeouts"`
}

func (r *firewallPlacementResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_placement"
}

func (r *firewallPlacementResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "Which servers a firewall group follows: every server of its location, the servers on some networks or the ones carrying some tags. " +
			"New matching servers are bound to the group automatically (within a couple of minutes), servers that stop matching are unbound.\n\n" +
			"One placement per group. It replaces explicit bindings: servers it does not select are detached, so do not combine it with " +
			"`piratetm_firewall_attachment` on the same group. Deleting it detaches every server of the group.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Same as `group_id`."),
			"project_id": projectAttribute(),
			"group_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_firewall_group`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"all_servers": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Follow every server of the group's location.",
			},
			"network_ids": schema.SetAttribute{
				ElementType: types.StringType, Optional: true,
				MarkdownDescription: "Follow the servers on these networks (`piratetm_network` ids or `default:<…>` project networks).",
			},
			"tags": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, MarkdownDescription: "Follow the servers carrying any of these tags.",
			},
			"exclude_network_ids": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, MarkdownDescription: "Leave out the servers on these networks.",
			},
			"exclude_tags": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, MarkdownDescription: "Leave out the servers carrying any of these tags.",
			},
		},
	}
}

func (r *firewallPlacementResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <group id> or <project id>/<group id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("group_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func networkRefs(ids []string) []client.FirewallPlacementNetwork {
	out := make([]client.FirewallPlacementNetwork, 0, len(ids))
	for _, id := range ids {
		out = append(out, client.FirewallPlacementNetwork{ID: id})
	}
	return out
}

func networkIDs(refs []client.FirewallPlacementNetwork) []string {
	out := make([]string, 0, len(refs))
	for _, n := range refs {
		out = append(out, n.ID)
	}
	return out
}

func (m *firewallPlacementModel) placement(ctx context.Context, diags *diag.Diagnostics) client.FirewallPlacement {
	return client.FirewallPlacement{AllVPS: m.AllServers.ValueBool(), Tags: listStrings(ctx, m.Tags, diags),
		ExcludeTags: listStrings(ctx, m.ExcludeTags, diags), Networks: networkRefs(listStrings(ctx, m.NetworkIDs, diags)),
		ExcludeNetworks: networkRefs(listStrings(ctx, m.ExcludeNetworkIDs, diags))}
}

func (m *firewallPlacementModel) fill(p client.FirewallPlacement) {
	m.AllServers = types.BoolValue(p.AllVPS)
	m.Tags = keepSetShape(m.Tags, p.Tags)
	m.ExcludeTags = keepSetShape(m.ExcludeTags, p.ExcludeTags)
	m.NetworkIDs = keepSetShape(m.NetworkIDs, networkIDs(p.Networks))
	m.ExcludeNetworkIDs = keepSetShape(m.ExcludeNetworkIDs, networkIDs(p.ExcludeNetworks))
}

func (r *firewallPlacementResource) apply(ctx context.Context, plan *firewallPlacementModel, diags *diag.Diagnostics) {
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(diags, "Cannot resolve the project", err)
		return
	}
	group := plan.GroupID.ValueString()
	p := plan.placement(ctx, diags)
	if diags.HasError() {
		return
	}
	op, err := r.client.SetFirewallPlacement(ctx, project, group, p)
	if err = r.nsSettleWrite(ctx, project, op, err, func(ctx context.Context) (bool, error) {
		g, err := r.client.GetFirewallGroup(ctx, project, group)
		return err == nil && g.Placement.AllVPS == p.AllVPS, err
	}); err != nil {
		addError(diags, "Cannot set the placement of the firewall group", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.ID = types.StringValue(group)
}

func (r *firewallPlacementResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallPlacementModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r.apply(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallPlacementResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallPlacementModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	g, err := r.client.GetFirewallGroup(ctx, project, state.GroupID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the firewall group", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(g.Placement)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *firewallPlacementResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan firewallPlacementModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r.apply(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallPlacementResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallPlacementModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, group := state.ProjectID.ValueString(), state.GroupID.ValueString()
	op, err := r.client.SetFirewallPlacement(ctx, project, group, client.FirewallPlacement{})
	if client.IsNotFound(err) {
		return
	}
	if err = r.nsSettleWrite(ctx, project, op, err, func(ctx context.Context) (bool, error) {
		g, err := r.client.GetFirewallGroup(ctx, project, group)
		if client.IsNotFound(err) {
			return true, nil
		}
		return err == nil && !g.Placement.AllVPS && len(g.Placement.Networks) == 0 && len(g.Placement.Tags) == 0, err
	}); err != nil {
		addError(&resp.Diagnostics, "Cannot clear the placement of the firewall group", err)
	}
}
