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
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerResource(func() resource.Resource { return &loadBalancerResource{} })
	registerResource(func() resource.Resource { return &upstreamResource{} })
	registerResource(func() resource.Resource { return &routeResource{} })
}

var balancerName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)

// ---------------------------------------------------------------- pool

type loadBalancerResource struct{ base }

type loadBalancerModel struct {
	ID              types.String   `tfsdk:"id"`
	ProjectID       types.String   `tfsdk:"project_id"`
	Name            types.String   `tfsdk:"name"`
	TariffID        types.String   `tfsdk:"tariff_id"`
	Location        types.String   `tfsdk:"location"`
	Nodes           types.Int64    `tfsdk:"nodes"`
	Engine          types.String   `tfsdk:"engine"`
	HTTPMode        types.String   `tfsdk:"http_mode"`
	DNSFailover     types.String   `tfsdk:"dns_failover"`
	PublicIPCountry types.String   `tfsdk:"public_ip_country"`
	CPUShare        types.Int64    `tfsdk:"cpu_share"`
	Status          types.String   `tfsdk:"status"`
	PublicIPs       types.List     `tfsdk:"public_ips"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

func (r *loadBalancerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer"
}

func (r *loadBalancerResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new load balancer.", "Changing it creates a new load balancer.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A managed load balancer: nodes of a tariff, each with its own public address, that terminate TLS and " +
			"send traffic to upstreams (`piratetm_load_balancer_upstream`) by routes (`piratetm_load_balancer_route`). " +
			"Billed by the hour: every node and its address.\n\n" +
			"In place: `name`, `nodes`, `engine` (the nodes are replaced one by one, the addresses stay), `http_mode`, `dns_failover` " +
			"and `cpu_share`. Deleting it deletes its routes and upstreams too.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Load balancer id (`pool-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name: 2–40 lowercase letters, digits and `-`, starting with a letter. Changed in place.",
				Validators: []validator.String{stringvalidator.RegexMatches(balancerName, "use 2–40 lowercase letters, digits and -, starting with a letter")},
			},
			"tariff_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Load balancer tariff (`service = \"balancers\"`). Changing it creates a new load balancer.",
				PlanModifiers: replace,
			},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new load balancer.", "Changing it creates a new load balancer.")},
			},
			"nodes": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Nodes, 1–20 (default — the tariff's). Changed in place.",
				Validators:    []validator.Int64{int64validator.Between(1, 20)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"engine": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("haproxy"),
				MarkdownDescription: "`haproxy` (default), `nginx`, `caddy` or `envoy`. Changed in place, node by node.",
				Validators:          []validator.String{stringvalidator.OneOf("haproxy", "nginx", "caddy", "envoy")},
			},
			"http_mode": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("redirect"),
				MarkdownDescription: "Plain HTTP on port 80: `redirect` to HTTPS (default), `acme_only` (certificate challenges only) or `disabled`.",
				Validators:          []validator.String{stringvalidator.OneOf("redirect", "acme_only", "disabled")},
			},
			"dns_failover": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("remove"),
				MarkdownDescription: "What happens to the DNS record of a node that goes down: `remove` (default) or `keep`.",
				Validators:          []validator.String{stringvalidator.OneOf("remove", "keep")},
			},
			"public_ip_country": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Country of the nodes' addresses (default — any). Only used when the load balancer is created.",
				Validators:    []validator.String{stringvalidator.RegexMatches(countryCode, "must be a two-letter country code")},
				PlanModifiers: replace,
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share of the nodes, 10–100 % (default 100).",
				Validators:    []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"status":     schema.StringAttribute{Computed: true, MarkdownDescription: "`provisioning`, `ready`, `degraded` or `failed`."},
			"public_ips": schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Addresses to point DNS records at."},
		},
	}
}

func (r *loadBalancerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("load balancer")(ctx, req, resp)
}

func (m *loadBalancerModel) fill(p client.BalancerPool) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	m.Engine = types.StringValue(p.Engine)
	m.HTTPMode = types.StringValue(p.HTTPMode)
	if p.DNSFailover != "" {
		m.DNSFailover = types.StringValue(p.DNSFailover)
	}
	m.Status = types.StringValue(p.Status)
	m.PublicIPs = stringList(p.PublicIPs)
	m.TariffID = keepIfNull(m.TariffID, idOrNull(p.Tariff))
	m.Location = keepIfNull(m.Location, locationOrNull(p.Location))
	m.Nodes = types.Int64Value(int64(len(p.ServingNodes())))
}

// waitBalancer waits until every node is online with its address and no
// engine change runs.
func (r *loadBalancerResource) waitBalancer(ctx context.Context, project, id string) (client.BalancerPool, error) {
	var out client.BalancerPool
	err := waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		p, err := r.client.GetBalancer(ctx, project, id)
		if err != nil {
			return false, err
		}
		out = p
		if p.Status == "failed" {
			return false, fmt.Errorf("the load balancer failed (%s)", p.Problem)
		}
		if p.EngineFailure != nil && p.EngineChange == nil {
			return false, fmt.Errorf("the engine change failed: %s", p.EngineFailure.Reason)
		}
		if p.EngineChange != nil || p.Status != "ready" && p.Status != "degraded" {
			return false, nil
		}
		for _, n := range p.ServingNodes() {
			if len(n.PublicIPs) == 0 || n.IPStatus == "pending" {
				return false, nil
			}
			if n.IPStatus == "failed" {
				return false, fmt.Errorf("node %s got no public address", n.ID)
			}
		}
		return true, nil
	})
	return out, err
}

func (r *loadBalancerResource) readShare(ctx context.Context, project string, m *loadBalancerModel) {
	if share, err := r.client.GetManagedCPUShare(ctx, project, "balancers", m.ID.ValueString(), ""); err == nil && share.CPUShare > 0 {
		m.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if m.CPUShare.IsUnknown() || m.CPUShare.IsNull() {
		m.CPUShare = types.Int64Value(100)
	}
}

func (r *loadBalancerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan loadBalancerModel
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
	body := map[string]any{"tariff_id": plan.TariffID.ValueString(), "name": plan.Name.ValueString(),
		"engine": plan.Engine.ValueString(), "http_mode": plan.HTTPMode.ValueString()}
	putString(body, "location", plan.Location)
	putInt(body, "nodes", plan.Nodes)
	putInt(body, "cpu_share", plan.CPUShare)
	if c := plan.PublicIPCountry.ValueString(); c != "" {
		body["public_ip_country"] = strings.ToUpper(c)
	}
	p, err := r.client.OrderBalancer(ctx, project, body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the load balancer", err)
		return
	}
	if p.ID == "" {
		addError(&resp.Diagnostics, "Cannot create the load balancer", fmt.Errorf("the answer names no load balancer"))
		return
	}
	plan.ProjectID = types.StringValue(project)
	failover := plan.DNSFailover
	plan.fill(p)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = types.Int64Value(100)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if p, err = r.waitBalancer(ctx, project, p.ID); err != nil {
		addError(&resp.Diagnostics, "The load balancer did not become ready", err)
		return
	}
	// DNS failover is not part of the order.
	if failover.ValueString() != "" && failover.ValueString() != p.DNSFailover {
		if err := r.client.UpdateBalancer(ctx, project, p.ID, map[string]any{"dns_failover": failover.ValueString()}); err != nil {
			addError(&resp.Diagnostics, "Cannot set the DNS failover of the load balancer", err)
			return
		}
		if p, err = r.client.GetBalancer(ctx, project, p.ID); err != nil {
			addError(&resp.Diagnostics, "Cannot read the load balancer", err)
			return
		}
	}
	plan.fill(p)
	r.readShare(ctx, project, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *loadBalancerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state loadBalancerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	p, err := r.client.GetBalancer(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the load balancer", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(p)
	r.readShare(ctx, project, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *loadBalancerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state loadBalancerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 180*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	upd := map[string]any{}
	if !plan.Name.Equal(state.Name) {
		upd["name"] = plan.Name.ValueString()
	}
	if !plan.HTTPMode.Equal(state.HTTPMode) {
		upd["http_mode"] = plan.HTTPMode.ValueString()
	}
	if !plan.DNSFailover.Equal(state.DNSFailover) {
		upd["dns_failover"] = plan.DNSFailover.ValueString()
	}
	if len(upd) > 0 {
		if err := r.client.UpdateBalancer(ctx, project, id, upd); err != nil {
			addError(&resp.Diagnostics, "Cannot change the load balancer", err)
			return
		}
	}
	if !plan.Nodes.IsUnknown() && !plan.Nodes.Equal(state.Nodes) {
		want, have := int(plan.Nodes.ValueInt64()), int(state.Nodes.ValueInt64())
		if want > have {
			if err := r.client.AddBalancerNodes(ctx, project, id, want-have); err != nil {
				addError(&resp.Diagnostics, "Cannot add nodes to the load balancer", err)
				return
			}
		}
		if want < have {
			p, err := r.client.GetBalancer(ctx, project, id)
			if err != nil {
				addError(&resp.Diagnostics, "Cannot read the load balancer", err)
				return
			}
			nodes := p.ServingNodes()
			// The newest nodes go first.
			sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].CreatedAt > nodes[j].CreatedAt })
			for i := 0; i < have-want && i < len(nodes); i++ {
				if err := r.client.RemoveBalancerNode(ctx, project, id, nodes[i].ID); err != nil && !client.IsNotFound(err) {
					addError(&resp.Diagnostics, "Cannot remove a node of the load balancer", err)
					return
				}
			}
		}
		if _, err := r.waitBalancer(ctx, project, id); err != nil {
			addError(&resp.Diagnostics, "The load balancer did not settle", err)
			return
		}
	}
	if !plan.Engine.Equal(state.Engine) {
		if err := r.client.ChangeBalancerEngine(ctx, project, id, plan.Engine.ValueString()); err != nil {
			addError(&resp.Diagnostics, "Cannot change the engine of the load balancer", err)
			return
		}
		if _, err := r.waitBalancer(ctx, project, id); err != nil {
			addError(&resp.Diagnostics, "The engine change did not finish", err)
			return
		}
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) {
		if err := r.client.SetManagedCPUShare(ctx, project, "balancers", id, "", int(plan.CPUShare.ValueInt64())); err != nil {
			addError(&resp.Diagnostics, "Cannot change the CPU share of the load balancer", err)
			return
		}
	}
	p, err := r.client.GetBalancer(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the load balancer", err)
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.fill(p)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = state.CPUShare
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *loadBalancerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state loadBalancerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteBalancer(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the load balancer", err)
	}
}

// ---------------------------------------------------------------- upstream

type upstreamResource struct{ base }

type upstreamModel struct {
	ID         types.String `tfsdk:"id"`
	ProjectID  types.String `tfsdk:"project_id"`
	BalancerID types.String `tfsdk:"load_balancer_id"`
	Name       types.String `tfsdk:"name"`
	Scheme     types.String `tfsdk:"scheme"`
	Algorithm  types.String `tfsdk:"algorithm"`
	HealthPath types.String `tfsdk:"health_check_path"`
	Interval   types.String `tfsdk:"health_check_interval"`
	Targets    types.List   `tfsdk:"targets"`
}

type targetModel struct {
	Address       types.String `tfsdk:"address"`
	ServerID      types.String `tfsdk:"server_id"`
	AddressSource types.String `tfsdk:"address_source"`
	Port          types.Int64  `tfsdk:"port"`
	Weight        types.Int64  `tfsdk:"weight"`
	Backup        types.Bool   `tfsdk:"backup"`
}

var targetType = map[string]attr.Type{"address": types.StringType, "server_id": types.StringType, "address_source": types.StringType,
	"port": types.Int64Type, "weight": types.Int64Type, "backup": types.BoolType}

func (r *upstreamResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer_upstream"
}

func (r *upstreamResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A set of backends of a load balancer that routes send traffic to: servers of the project " +
			"(by `server_id`, reached on their private address) or addresses.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Upstream id (`upstream-…`)."),
			"project_id": projectAttribute(),
			"load_balancer_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_load_balancer`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name (at most 100 characters).",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"scheme": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("http"),
				MarkdownDescription: "How the load balancer talks to the backends: `http` (default), `https` or `tcp` (for stream routes).",
				Validators:          []validator.String{stringvalidator.OneOf("http", "https", "tcp")},
			},
			"algorithm": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("round_robin"),
				MarkdownDescription: "`round_robin` (default), `least_conn`, `ip_hash` or `random`.",
				Validators:          []validator.String{stringvalidator.OneOf("round_robin", "least_conn", "ip_hash", "random")},
			},
			"health_check_path": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Path of an active HTTP health check, e.g. `/healthz`; left out — no active check.",
			},
			"health_check_interval": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("5s"),
				MarkdownDescription: "Interval of the health check (default `5s`).",
			},
			"targets": schema.ListNestedAttribute{
				Required: true, MarkdownDescription: "Backends (1–100).",
				Validators: []validator.List{listvalidator.SizeBetween(1, 100)},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"address":   schema.StringAttribute{Optional: true, MarkdownDescription: "IP address or host name (public, or in the project's networks)."},
					"server_id": schema.StringAttribute{Optional: true, MarkdownDescription: "A server of the project: the `server_id` of a `piratetm_vps`."},
					"address_source": schema.StringAttribute{
						Optional: true, Computed: true, Default: stringdefault.StaticString("private"),
						MarkdownDescription: "Which address of the server: `private` (default) or `public`.",
						Validators:          []validator.String{stringvalidator.OneOf("private", "public")},
					},
					"port": schema.Int64Attribute{
						Required: true, MarkdownDescription: "Port of the backend.",
						Validators: []validator.Int64{int64validator.Between(1, 65535)},
					},
					"weight": schema.Int64Attribute{
						Optional: true, Computed: true, Default: int64default.StaticInt64(100),
						MarkdownDescription: "Share of the traffic, 0–1000 (default 100).",
						Validators:          []validator.Int64{int64validator.Between(0, 1000)},
					},
					"backup": schema.BoolAttribute{
						Optional: true, Computed: true, Default: booldefault.StaticBool(false),
						MarkdownDescription: "Only used when the other backends are down.",
					},
				}},
			},
		},
	}
}

func (r *upstreamResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("upstream")(ctx, req, resp)
}

func (m *upstreamModel) body(ctx context.Context, diags *diag.Diagnostics) client.Upstream {
	u := client.Upstream{Name: m.Name.ValueString(), PoolID: m.BalancerID.ValueString(), Enabled: true,
		Scheme: m.Scheme.ValueString(), Algorithm: m.Algorithm.ValueString()}
	if p := m.HealthPath.ValueString(); p != "" {
		u.Health = &client.UpstreamHealth{Enabled: true, Path: p, Interval: m.Interval.ValueString(), Timeout: "2s", Rises: 2, Falls: 3}
	} else {
		u.Health = &client.UpstreamHealth{Enabled: false}
	}
	var targets []targetModel
	diags.Append(m.Targets.ElementsAs(ctx, &targets, false)...)
	for i, t := range targets {
		tg := client.UpstreamTarget{Port: int(t.Port.ValueInt64()), Weight: int(t.Weight.ValueInt64()), Role: "active"}
		if t.Backup.ValueBool() {
			tg.Role = "backup"
		}
		switch {
		case t.ServerID.ValueString() != "":
			tg.Ref = "vps:" + t.ServerID.ValueString()
			tg.AddressSource = t.AddressSource.ValueString()
		case t.Address.ValueString() != "":
			tg.Address = t.Address.ValueString()
		default:
			diags.AddAttributeError(path.Root("targets").AtListIndex(i), "Target without a backend", "Set address or server_id.")
		}
		u.Targets = append(u.Targets, tg)
	}
	return u
}

// fill keeps the configured targets: the platform resolves server targets to
// addresses, which are not configuration.
func (m *upstreamModel) fill(u client.Upstream) {
	m.ID = types.StringValue(u.ID)
	m.Name = types.StringValue(u.Name)
	if u.PoolID != "" {
		m.BalancerID = types.StringValue(u.PoolID)
	}
	m.Scheme = types.StringValue(u.Scheme)
	m.Algorithm = types.StringValue(u.Algorithm)
	if u.Health != nil && u.Health.Enabled {
		m.HealthPath = types.StringValue(u.Health.Path)
		if u.Health.Interval != "" {
			m.Interval = types.StringValue(u.Health.Interval)
		}
	} else {
		m.HealthPath = types.StringNull()
	}
	if m.Targets.IsNull() || m.Targets.IsUnknown() {
		// An imported upstream: rebuild the targets from the platform's view.
		var elems []attr.Value
		for _, t := range u.Targets {
			server, address := types.StringNull(), types.StringNull()
			if strings.HasPrefix(t.Ref, "vps:") {
				server = types.StringValue(strings.TrimPrefix(t.Ref, "vps:"))
			} else {
				address = types.StringValue(t.Address)
			}
			source := t.AddressSource
			if source == "" {
				source = "private"
			}
			weight := t.Weight
			if weight == 0 {
				weight = 100
			}
			elems = append(elems, types.ObjectValueMust(targetType, map[string]attr.Value{
				"address": address, "server_id": server, "address_source": types.StringValue(source),
				"port": types.Int64Value(int64(t.Port)), "weight": types.Int64Value(int64(weight)), "backup": types.BoolValue(t.Role == "backup")}))
		}
		m.Targets = types.ListValueMust(types.ObjectType{AttrTypes: targetType}, elems)
	}
}

func (r *upstreamResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan upstreamModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	u, err := r.client.SaveUpstream(ctx, project, "", body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the upstream", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(u)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *upstreamResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state upstreamModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	u, err := r.client.GetUpstream(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the upstream", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(u)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *upstreamResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state upstreamModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	u, err := r.client.SaveUpstream(ctx, state.ProjectID.ValueString(), state.ID.ValueString(), body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot change the upstream", err)
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.fill(u)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *upstreamResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state upstreamModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteUpstream(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the upstream", err)
	}
}

// ---------------------------------------------------------------- route

type routeResource struct{ base }

type routeModel struct {
	ID            types.String `tfsdk:"id"`
	ProjectID     types.String `tfsdk:"project_id"`
	BalancerID    types.String `tfsdk:"load_balancer_id"`
	UpstreamID    types.String `tfsdk:"upstream_id"`
	Name          types.String `tfsdk:"name"`
	Description   types.String `tfsdk:"description"`
	Layer         types.String `tfsdk:"layer"`
	Hosts         types.Set    `tfsdk:"hosts"`
	TLS           types.Bool   `tfsdk:"tls"`
	RedirectHTTP  types.Bool   `tfsdk:"redirect_http"`
	CertificateID types.String `tfsdk:"certificate_id"`
	ManageDNS     types.Bool   `tfsdk:"manage_dns"`
	ListenPort    types.Int64  `tfsdk:"listen_port"`
	Protocol      types.String `tfsdk:"protocol"`
	ProxyProtocol types.Bool   `tfsdk:"proxy_protocol"`
	AllowCIDRs    types.Set    `tfsdk:"allow_cidrs"`
	DenyCIDRs     types.Set    `tfsdk:"deny_cidrs"`
	AllowListIDs  types.Set    `tfsdk:"allow_access_list_ids"`
	DenyListIDs   types.Set    `tfsdk:"deny_access_list_ids"`
	Enabled       types.Bool   `tfsdk:"enabled"`
	PublishError  types.String `tfsdk:"publish_error"`
}

func (r *routeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer_route"
}

func (r *routeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A route of a load balancer: HTTP(S) traffic for some host names (`layer = \"http\"`), or the TCP/UDP traffic " +
			"of a port (`layer = \"stream\"`), sent to an upstream. HTTP routes get a certificate from Let's Encrypt and can publish " +
			"their host names in the project's DNS zones.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Route id (`route-…`)."),
			"project_id": projectAttribute(),
			"load_balancer_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_load_balancer`.",
			},
			"upstream_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Id of the `piratetm_load_balancer_upstream` traffic goes to.",
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name (at most 100 characters).",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"description": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "Description.",
			},
			"layer": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("http"),
				MarkdownDescription: "`http` (default) or `stream` (TCP/UDP of a port). Changing it creates a new route.",
				Validators:          []validator.String{stringvalidator.OneOf("http", "stream")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"hosts": schema.SetAttribute{
				ElementType: types.StringType, Optional: true,
				MarkdownDescription: "HTTP: the host names of the route (`*.` wildcards allowed), 1–50.",
			},
			"tls": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "HTTP: serve HTTPS (default `true`) with a certificate issued and renewed by the platform, or `certificate_id`.",
			},
			"redirect_http": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "HTTP: redirect plain HTTP to HTTPS (default `true`).",
			},
			"certificate_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "HTTP: a certificate of the project instead of one the platform issues.",
			},
			"manage_dns": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "HTTP: publish the host names in the project's DNS zones, pointing at the load balancer's nodes.",
			},
			"listen_port": schema.Int64Attribute{
				Optional: true, MarkdownDescription: "Stream: the port the load balancer listens on.",
				Validators: []validator.Int64{int64validator.Between(1, 65535)},
			},
			"protocol": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("tcp"),
				MarkdownDescription: "Stream: `tcp` (default) or `udp`.",
				Validators:          []validator.String{stringvalidator.OneOf("tcp", "udp")},
			},
			"proxy_protocol": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Stream: send the PROXY protocol header to the backends.",
			},
			"allow_cidrs":           schema.SetAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "Only these addresses may use the route."},
			"deny_cidrs":            schema.SetAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "These addresses may not use the route."},
			"allow_access_list_ids": schema.SetAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "Only the sources of these `piratetm_access_list` resources may use the route."},
			"deny_access_list_ids":  schema.SetAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "The sources of these access lists may not use the route."},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "Whether the route serves traffic (default `true`).",
			},
			"publish_error": schema.StringAttribute{Computed: true, MarkdownDescription: "Why the route is not on the nodes, when it is not."},
		},
	}
}

func (r *routeResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg routeModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Layer.IsUnknown() {
		return
	}
	if cfg.Layer.ValueString() == "stream" {
		if cfg.ListenPort.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("listen_port"), "listen_port is required", "A stream route listens on a port.")
		}
		return
	}
	if cfg.Hosts.IsNull() || !cfg.Hosts.IsUnknown() && len(cfg.Hosts.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("hosts"), "hosts is required", "An HTTP route names its host names.")
	}
}

func (r *routeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	managedImport("route")(ctx, req, resp)
}

func (m *routeModel) body(ctx context.Context, diags *diag.Diagnostics) client.Route {
	rt := client.Route{Name: m.Name.ValueString(), Description: m.Description.ValueString(), PoolID: m.BalancerID.ValueString(),
		UpstreamID: m.UpstreamID.ValueString(), Enabled: m.Enabled.ValueBool(), Layer: m.Layer.ValueString(), Hosts: []string{}}
	access := &client.RouteAccess{Allow: listStrings(ctx, m.AllowCIDRs, diags), Deny: listStrings(ctx, m.DenyCIDRs, diags),
		AllowLists: listStrings(ctx, m.AllowListIDs, diags), DenyLists: listStrings(ctx, m.DenyListIDs, diags)}
	rt.Options = &client.RouteOptions{Access: access}
	if rt.Layer == "stream" {
		rt.ListenPort = int(m.ListenPort.ValueInt64())
		rt.Protocol = m.Protocol.ValueString()
		rt.ProxyProtocol = m.ProxyProtocol.ValueBool()
		return rt
	}
	rt.Hosts = listStrings(ctx, m.Hosts, diags)
	rt.TLS = &client.RouteTLS{Enabled: m.TLS.ValueBool(), Managed: m.CertificateID.ValueString() == "" && m.TLS.ValueBool(),
		RedirectHTTP: m.RedirectHTTP.ValueBool() && m.TLS.ValueBool(), CertificateID: m.CertificateID.ValueString()}
	rt.DNS = &client.RouteDNS{Managed: m.ManageDNS.ValueBool()}
	return rt
}

func (m *routeModel) fill(rt client.Route) {
	m.ID = types.StringValue(rt.ID)
	m.Name = types.StringValue(rt.Name)
	m.Description = types.StringValue(rt.Description)
	if rt.PoolID != "" {
		m.BalancerID = types.StringValue(rt.PoolID)
	}
	if rt.UpstreamID != "" {
		m.UpstreamID = types.StringValue(rt.UpstreamID)
	}
	if rt.Layer != "" {
		m.Layer = types.StringValue(rt.Layer)
	}
	m.Enabled = types.BoolValue(rt.Enabled)
	if rt.Layer == "stream" {
		m.ListenPort = types.Int64Value(int64(rt.ListenPort))
		if rt.Protocol != "" {
			m.Protocol = types.StringValue(rt.Protocol)
		}
		m.ProxyProtocol = types.BoolValue(rt.ProxyProtocol)
	} else {
		m.Hosts = keepSetShape(m.Hosts, rt.Hosts)
		if rt.TLS != nil {
			m.TLS = types.BoolValue(rt.TLS.Enabled)
			m.RedirectHTTP = types.BoolValue(rt.TLS.RedirectHTTP || !rt.TLS.Enabled && m.RedirectHTTP.ValueBool())
			if !rt.TLS.Managed && rt.TLS.CertificateID != "" {
				m.CertificateID = types.StringValue(rt.TLS.CertificateID)
			}
		}
		if rt.DNS != nil {
			m.ManageDNS = types.BoolValue(rt.DNS.Managed)
		}
	}
	if rt.Options != nil && rt.Options.Access != nil {
		a := rt.Options.Access
		m.AllowCIDRs, m.DenyCIDRs = keepSetShape(m.AllowCIDRs, a.Allow), keepSetShape(m.DenyCIDRs, a.Deny)
		m.AllowListIDs, m.DenyListIDs = keepSetShape(m.AllowListIDs, a.AllowLists), keepSetShape(m.DenyListIDs, a.DenyLists)
	}
	m.PublishError = types.StringValue(rt.PublishError)
}

func (r *routeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan routeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	rt, err := r.client.SaveRoute(ctx, project, "", body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the route", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.fill(rt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *routeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state routeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	rt, err := r.client.GetRoute(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the route", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(rt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *routeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state routeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	rt, err := r.client.SaveRoute(ctx, state.ProjectID.ValueString(), state.ID.ValueString(), body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot change the route", err)
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.fill(rt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *routeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state routeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteRoute(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the route", err)
	}
}
