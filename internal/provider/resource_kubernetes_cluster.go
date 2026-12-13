package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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

func init() {
	registerResource(func() resource.Resource { return &kubernetesClusterResource{} })
	registerDataSource(func() datasource.DataSource { return &kubeconfigDataSource{} })
}

var poolName = regexp.MustCompile(`^[a-z][a-z0-9]{0,14}$`)

type kubernetesClusterResource struct{ base }

type kubernetesClusterModel struct {
	ID           types.String   `tfsdk:"id"`
	ProjectID    types.String   `tfsdk:"project_id"`
	Name         types.String   `tfsdk:"name"`
	Location     types.String   `tfsdk:"location"`
	Version      types.String   `tfsdk:"version"`
	NetworkID    types.String   `tfsdk:"network_id"`
	ControlPlane types.Object   `tfsdk:"control_plane"`
	Pools        types.Map      `tfsdk:"pools"`
	APIHostname  types.String   `tfsdk:"api_hostname"`
	APIZoneID    types.String   `tfsdk:"api_zone_id"`
	Status       types.String   `tfsdk:"status"`
	FullName     types.String   `tfsdk:"full_name"`
	APIURL       types.String   `tfsdk:"api_url"`
	CACert       types.String   `tfsdk:"ca_cert"`
	Kubeconfig   types.String   `tfsdk:"kubeconfig"`
	Timeouts     timeouts.Value `tfsdk:"timeouts"`
}

type controlPlaneModel struct {
	TariffID types.String `tfsdk:"tariff_id"`
	Count    types.Int64  `tfsdk:"count"`
	CPUShare types.Int64  `tfsdk:"cpu_share"`
}

type poolModel struct {
	TariffID types.String `tfsdk:"tariff_id"`
	Count    types.Int64  `tfsdk:"count"`
	Labels   types.Map    `tfsdk:"labels"`
	Taints   types.Set    `tfsdk:"taints"`
	CPUShare types.Int64  `tfsdk:"cpu_share"`
}

var controlPlaneType = map[string]attr.Type{"tariff_id": types.StringType, "count": types.Int64Type, "cpu_share": types.Int64Type}

var poolType = map[string]attr.Type{"tariff_id": types.StringType, "count": types.Int64Type,
	"labels": types.MapType{ElemType: types.StringType}, "taints": types.SetType{ElemType: types.StringType}, "cpu_share": types.Int64Type}

const controlPlanePool = "cp"

func (r *kubernetesClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_cluster"
}

func (r *kubernetesClusterResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A managed Kubernetes cluster (RKE2 with Cilium and Traefik): a control plane and worker pools of tariffs in the project's " +
			"private network, and a load balancer publishing its API. Billed by the hour: every node, the service fee and the API load balancer.\n\n" +
			"In place: `version` (a newer stable release, one minor step at a time), the control plane `count` (1, 3 or 5), " +
			"each pool's `count` and `cpu_share`, adding and removing pools. A pool's tariff, labels and taints cannot change: " +
			"add a pool under a new name, then remove the old one (a removed pool's name stays taken).\n\n" +
			"Creating a cluster takes 15–40 minutes.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Cluster id (`kc-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Cluster name: 3–32 lowercase letters, digits and `-`, starting with a letter.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: replace,
			},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the control plane tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")},
			},
			"version": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "RKE2 release, e.g. `v1.35.4+rke2r1` (default — the latest stable). Upgraded in place, one minor version at a time.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"network_id": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Private network of the nodes (default — the project network of the location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")},
			},
			"control_plane": schema.SingleNestedAttribute{
				Required: true, MarkdownDescription: "The control plane (pool `cp`).",
				Attributes: map[string]schema.Attribute{
					"tariff_id": schema.StringAttribute{
						Required: true, MarkdownDescription: "Tariff of the control plane nodes (at least 2 vCPU, 4 GB). Changing it creates a new cluster.",
						PlanModifiers: replace,
					},
					"count": schema.Int64Attribute{
						Required: true, MarkdownDescription: "1, 3 or 5 nodes. Changed in place.",
						Validators: []validator.Int64{int64validator.OneOf(1, 3, 5)},
					},
					"cpu_share": schema.Int64Attribute{
						Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share, 10–100 % (default 100).",
						Validators:    []validator.Int64{int64validator.Between(10, 100)},
						PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
					},
				},
			},
			"pools": schema.MapNestedAttribute{
				Required:            true,
				MarkdownDescription: "Worker pools by name (1–15 lowercase letters and digits, not `cp`), at least one, at most 9.",
				Validators: []validator.Map{mapvalidator.SizeBetween(1, 9),
					mapvalidator.KeysAre(stringvalidator.RegexMatches(poolName, "use 1–15 lowercase letters and digits, starting with a letter"),
						stringvalidator.NoneOf(controlPlanePool))},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"tariff_id": schema.StringAttribute{Required: true, MarkdownDescription: "Tariff of the nodes (at least 1 vCPU, 2 GB)."},
					"count": schema.Int64Attribute{
						Required: true, MarkdownDescription: "Nodes, 1–50. Changed in place.",
						Validators: []validator.Int64{int64validator.Between(1, 50)},
					},
					"labels": schema.MapAttribute{
						ElementType: types.StringType, Optional: true, MarkdownDescription: "Kubernetes labels of the nodes.",
					},
					"taints": schema.SetAttribute{
						ElementType: types.StringType, Optional: true,
						MarkdownDescription: "Taints of the nodes: `key[=value]:NoSchedule|PreferNoSchedule|NoExecute`.",
					},
					"cpu_share": schema.Int64Attribute{
						Optional: true, Computed: true, MarkdownDescription: "Guaranteed CPU share, 10–100 % (default 100). Changed in place.",
						Validators:    []validator.Int64{int64validator.Between(10, 100)},
						PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
					},
				}},
			},
			"api_hostname": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Publish the API at `https://<api_hostname>:6443`: a name in a DNS zone of the project. " +
					"Left out, the API is published at the load balancer's address.",
				PlanModifiers: replace,
			},
			"api_zone_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "DNS zone holding `api_hostname` (default — the longest matching zone).",
				PlanModifiers: replace,
			},
			"status": schema.StringAttribute{
				Computed: true, MarkdownDescription: "`provisioning`, `ready`, `degraded`, `offline`, `failed` or `deleting`.",
			},
			"full_name":  computedString("Full name of the cluster on the platform."),
			"api_url":    schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the Kubernetes API."},
			"ca_cert":    computedString("CA certificate of the API (PEM)."),
			"kubeconfig": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Cluster administrator's kubeconfig (system:masters). Read once, when the cluster is ready."},
		},
	}
}

// ModifyPlan refuses in-place changes the platform cannot make to a pool.
func (r *kubernetesClusterResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state kubernetesClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || plan.Pools.IsUnknown() || state.Pools.IsNull() {
		return
	}
	planned, had := pools(ctx, plan.Pools, &resp.Diagnostics), pools(ctx, state.Pools, &resp.Diagnostics)
	for name, p := range planned {
		old, ok := had[name]
		if !ok || p.TariffID.IsUnknown() {
			continue
		}
		if !p.TariffID.Equal(old.TariffID) || !p.Labels.Equal(old.Labels) && !(emptyMap(p.Labels) && emptyMap(old.Labels)) ||
			!p.Taints.Equal(old.Taints) && !(emptySet(p.Taints) && emptySet(old.Taints)) {
			resp.Diagnostics.AddAttributeError(path.Root("pools").AtMapKey(name), "Pool cannot change in place",
				"The tariff, labels and taints of a pool are fixed. Add a pool under a new name with the new settings, "+
					"apply, then remove pool \""+name+"\" (its name stays taken).")
		}
	}
}

func emptyMap(m types.Map) bool { return m.IsNull() || len(m.Elements()) == 0 }
func emptySet(s types.Set) bool { return s.IsNull() || len(s.Elements()) == 0 }

func pools(ctx context.Context, m types.Map, diags *diag.Diagnostics) map[string]poolModel {
	out := map[string]poolModel{}
	if !m.IsNull() && !m.IsUnknown() {
		diags.Append(m.ElementsAs(ctx, &out, false)...)
	}
	return out
}

func (r *kubernetesClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <cluster id> or <project id>/<cluster id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

func mapStrings(ctx context.Context, m types.Map, diags *diag.Diagnostics) map[string]string {
	out := map[string]string{}
	if !m.IsNull() && !m.IsUnknown() {
		diags.Append(m.ElementsAs(ctx, &out, false)...)
	}
	return out
}

func (r *kubernetesClusterResource) poolInput(ctx context.Context, name string, p poolModel, diags *diag.Diagnostics) client.K8sPoolInput {
	in := client.K8sPoolInput{Name: name, TariffID: p.TariffID.ValueString(), Count: int(p.Count.ValueInt64()),
		Labels: mapStrings(ctx, p.Labels, diags), Taints: listStrings(ctx, p.Taints, diags)}
	if !p.CPUShare.IsNull() && !p.CPUShare.IsUnknown() {
		in.CPUShare = int(p.CPUShare.ValueInt64())
	}
	return in
}

// fill copies what the platform reports; CPU shares come from shares. While
// a plan is applied (applying), the CPU shares it names are kept as planned.
func (m *kubernetesClusterModel) fill(ctx context.Context, c client.K8sCluster, shares map[string]int, applying bool, diags *diag.Diagnostics) {
	m.ID = types.StringValue(c.ID)
	m.Name = types.StringValue(c.Name)
	m.Version = types.StringValue(c.Version)
	m.Status = types.StringValue(c.Status)
	m.FullName = types.StringValue(c.FullName)
	m.APIURL = types.StringValue(c.APIURL)
	m.CACert = types.StringValue(c.CACert)
	m.Location = keepIfNull(m.Location, locationOrNull(c.Location))
	if c.NetworkID != "" {
		m.NetworkID = types.StringValue(c.NetworkID)
	} else if m.NetworkID.IsUnknown() {
		m.NetworkID = types.StringNull()
	}
	share := func(name string, prior types.Int64) types.Int64 {
		if applying && !prior.IsUnknown() {
			return prior
		}
		if v, ok := shares[name]; ok && v > 0 {
			return types.Int64Value(int64(v))
		}
		if prior.IsNull() || prior.IsUnknown() {
			return types.Int64Value(100)
		}
		return prior
	}
	var cp controlPlaneModel
	if !m.ControlPlane.IsNull() && !m.ControlPlane.IsUnknown() {
		diags.Append(m.ControlPlane.As(ctx, &cp, objectAsOptions)...)
	}
	if p, ok := c.Pool(controlPlanePool); ok {
		cp.Count = types.Int64Value(int64(p.Count))
		cp.TariffID = keepIfNull(cp.TariffID, idOrNull(p.Tariff))
	}
	cp.CPUShare = share(controlPlanePool, cp.CPUShare)
	m.ControlPlane = types.ObjectValueMust(controlPlaneType, map[string]attr.Value{
		"tariff_id": cp.TariffID, "count": cp.Count, "cpu_share": cp.CPUShare})
	prior := pools(ctx, m.Pools, diags)
	out := map[string]attr.Value{}
	for _, p := range c.Spec.Pools {
		if p.Name == controlPlanePool || p.Count == 0 {
			continue
		}
		old := prior[p.Name]
		labels := old.Labels
		if len(p.Labels) > 0 || !old.Labels.IsNull() && !old.Labels.IsUnknown() {
			elems := map[string]attr.Value{}
			for k, v := range p.Labels {
				elems[k] = types.StringValue(v)
			}
			labels = types.MapValueMust(types.StringType, elems)
		}
		if labels.IsUnknown() {
			labels = types.MapNull(types.StringType)
		}
		taints := keepSetShape(old.Taints, p.Taints)
		tariff := keepIfNull(old.TariffID, idOrNull(p.Tariff))
		if tariff.IsUnknown() {
			tariff = types.StringNull()
		}
		out[p.Name] = types.ObjectValueMust(poolType, map[string]attr.Value{
			"tariff_id": tariff, "count": types.Int64Value(int64(p.Count)), "labels": labels, "taints": taints,
			"cpu_share": share(p.Name, old.CPUShare)})
	}
	m.Pools = types.MapValueMust(types.ObjectType{AttrTypes: poolType}, out)
}

func (r *kubernetesClusterResource) reader(project, id string) func(context.Context) (managedState, error) {
	return func(ctx context.Context) (managedState, error) {
		d, err := r.client.GetK8sCluster(ctx, project, id)
		if err != nil {
			return managedState{}, err
		}
		st := managedState{status: d.Cluster.Status, message: d.Cluster.StatusMessage, op: d.Operation}
		// Ready means the first server is built too.
		if managedUp[st.status] && !d.Cluster.Initialized {
			st.status = "provisioning"
		}
		return st, nil
	}
}

// shares reads the CPU share of every pool (best effort).
func (r *kubernetesClusterResource) shares(ctx context.Context, project, id string, c client.K8sCluster) map[string]int {
	out := map[string]int{}
	for _, p := range c.Spec.Pools {
		if p.Count == 0 {
			continue
		}
		if s, err := r.client.GetManagedCPUShare(ctx, project, "kubernetes", id, p.Name); err == nil {
			out[p.Name] = s.CPUShare
		}
	}
	return out
}

func (r *kubernetesClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan kubernetesClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 90*time.Minute)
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
	var cp controlPlaneModel
	resp.Diagnostics.Append(plan.ControlPlane.As(ctx, &cp, objectAsOptions)...)
	cpBody := map[string]any{"tariff_id": cp.TariffID.ValueString(), "count": cp.Count.ValueInt64()}
	putInt(cpBody, "cpu_share", cp.CPUShare)
	names := make([]string, 0)
	planned := pools(ctx, plan.Pools, &resp.Diagnostics)
	for name := range planned {
		names = append(names, name)
	}
	sort.Strings(names)
	poolBodies := make([]client.K8sPoolInput, 0, len(names))
	for _, name := range names {
		poolBodies = append(poolBodies, r.poolInput(ctx, name, planned[name], &resp.Diagnostics))
	}
	body := map[string]any{"name": plan.Name.ValueString(), "control_plane": cpBody, "pools": poolBodies}
	putString(body, "location", plan.Location)
	putString(body, "version", plan.Version)
	putString(body, "network_id", plan.NetworkID)
	if host := plan.APIHostname.ValueString(); host != "" {
		api := map[string]any{"hostname": host}
		if z := client.ParseID(plan.APIZoneID.ValueString()); z > 0 {
			api["zone_id"] = z
		}
		body["api"] = api
	}
	if resp.Diagnostics.HasError() {
		return
	}
	raw, err := r.client.OrderManaged(ctx, project, "kubernetes", body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the Kubernetes cluster", err)
		return
	}
	var created client.K8sDetail
	if err := json.Unmarshal(raw, &created); err != nil || created.Cluster.ID == "" {
		addError(&resp.Diagnostics, "Cannot create the Kubernetes cluster", fmt.Errorf("the answer names no cluster: %v", err))
		return
	}
	id := created.Cluster.ID
	plan.ProjectID = types.StringValue(project)
	plan.Kubeconfig = types.StringValue("")
	plan.fill(ctx, created.Cluster, nil, true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if err := waitManagedUp(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The Kubernetes cluster did not become ready", err)
		return
	}
	// The API is published a moment after the bootstrap; the kubeconfig names it.
	var cfg client.Kubeconfig
	err = waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		d, err := r.client.GetK8sCluster(ctx, project, id)
		if err != nil {
			return false, err
		}
		if d.Cluster.API != nil && d.Cluster.API.Status != "" && d.Cluster.API.Status != "published" {
			if d.Cluster.API.Status == "error" {
				return false, fmt.Errorf("the API could not be published: %s", d.Cluster.API.Message)
			}
			return false, nil
		}
		cfg, err = r.client.GetKubeconfig(ctx, project, id)
		if client.HasCode(err, "kubeconfig_not_ready") {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		resp.Diagnostics.AddWarning("The kubeconfig is not available yet",
			fmt.Sprintf("The cluster runs, but its API is not published yet (%v). Refresh later, or read it with the piratetm_kubernetes_kubeconfig data source.", err))
	} else {
		plan.Kubeconfig = types.StringValue(cfg.Kubeconfig)
	}
	d, err := r.client.GetK8sCluster(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the Kubernetes cluster", err)
		return
	}
	plan.fill(ctx, d.Cluster, r.shares(ctx, project, id, d.Cluster), true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *kubernetesClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state kubernetesClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	d, err := r.client.GetK8sCluster(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) || err == nil && d.Cluster.Status == "deleting" {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the Kubernetes cluster", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(ctx, d.Cluster, r.shares(ctx, project, state.ID.ValueString(), d.Cluster), false, &resp.Diagnostics)
	if state.Kubeconfig.ValueString() == "" && managedUp[d.Cluster.Status] {
		if cfg, err := r.client.GetKubeconfig(ctx, project, state.ID.ValueString()); err == nil {
			state.Kubeconfig = types.StringValue(cfg.Kubeconfig)
		}
	}
	if state.Kubeconfig.IsNull() || state.Kubeconfig.IsUnknown() {
		state.Kubeconfig = types.StringValue("")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *kubernetesClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state kubernetesClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 90*time.Minute)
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
			addError(&resp.Diagnostics, "Cannot change the "+what+" of the Kubernetes cluster", err)
			return false
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The "+what+" change did not finish", err)
			return false
		}
		return true
	}
	if !plan.Version.IsUnknown() && !plan.Version.IsNull() && !plan.Version.Equal(state.Version) {
		if !step("version", func() error { return r.client.UpgradeK8sCluster(ctx, project, id, plan.Version.ValueString()) }) {
			return
		}
	}
	var cp, cpOld controlPlaneModel
	resp.Diagnostics.Append(plan.ControlPlane.As(ctx, &cp, objectAsOptions)...)
	resp.Diagnostics.Append(state.ControlPlane.As(ctx, &cpOld, objectAsOptions)...)
	if !cp.Count.Equal(cpOld.Count) {
		if !step("control plane size", func() error {
			return r.client.ScaleK8sPool(ctx, project, id, controlPlanePool, int(cp.Count.ValueInt64()))
		}) {
			return
		}
	}
	if !cp.CPUShare.IsUnknown() && !cp.CPUShare.IsNull() && !cp.CPUShare.Equal(cpOld.CPUShare) {
		if !step("control plane CPU share", func() error {
			return r.client.SetManagedCPUShare(ctx, project, "kubernetes", id, controlPlanePool, int(cp.CPUShare.ValueInt64()))
		}) {
			return
		}
	}
	planned, had := pools(ctx, plan.Pools, &resp.Diagnostics), pools(ctx, state.Pools, &resp.Diagnostics)
	names := make([]string, 0, len(planned))
	for name := range planned {
		names = append(names, name)
	}
	sort.Strings(names)
	// New pools first, so the cluster never runs short of workers.
	for _, name := range names {
		if _, ok := had[name]; !ok {
			in := r.poolInput(ctx, name, planned[name], &resp.Diagnostics)
			if !step("pools", func() error { return r.client.AddK8sPool(ctx, project, id, in) }) {
				return
			}
		}
	}
	for _, name := range names {
		old, ok := had[name]
		if !ok {
			continue
		}
		p := planned[name]
		if !p.Count.Equal(old.Count) {
			if !step("size of pool "+name, func() error { return r.client.ScaleK8sPool(ctx, project, id, name, int(p.Count.ValueInt64())) }) {
				return
			}
		}
		if !p.CPUShare.IsUnknown() && !p.CPUShare.IsNull() && !p.CPUShare.Equal(old.CPUShare) {
			if !step("CPU share of pool "+name, func() error {
				return r.client.SetManagedCPUShare(ctx, project, "kubernetes", id, name, int(p.CPUShare.ValueInt64()))
			}) {
				return
			}
		}
	}
	gone := make([]string, 0)
	for name := range had {
		if _, ok := planned[name]; !ok {
			gone = append(gone, name)
		}
	}
	slices.Sort(gone)
	for _, name := range gone {
		if !step("pools", func() error { return r.client.RemoveK8sPool(ctx, project, id, name) }) {
			return
		}
	}
	d, err := r.client.GetK8sCluster(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the Kubernetes cluster", err)
		return
	}
	plan.ID, plan.ProjectID, plan.Kubeconfig = state.ID, state.ProjectID, state.Kubeconfig
	plan.fill(ctx, d.Cluster, r.shares(ctx, project, id, d.Cluster), true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *kubernetesClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state kubernetesClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 40*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	if err := r.client.DeleteK8sCluster(ctx, project, id); err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the Kubernetes cluster", err)
		return
	}
	if err := waitManagedGone(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The Kubernetes cluster was not deleted in time", err)
	}
}

// ---------------------------------------------------------------- kubeconfig

type kubeconfigDataSource struct{ dataBase }

type kubeconfigModel struct {
	ProjectID  types.String `tfsdk:"project_id"`
	ClusterID  types.String `tfsdk:"cluster_id"`
	APIURL     types.String `tfsdk:"api_url"`
	Kubeconfig types.String `tfsdk:"kubeconfig"`
}

func (d *kubeconfigDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_kubeconfig"
}

func (d *kubeconfigDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "The administrator's kubeconfig of a managed Kubernetes cluster (system:masters). " +
			"Every read is written to the cluster's journal. The value ends up in the Terraform state: protect it.",
		Attributes: map[string]dsschema.Attribute{
			"project_id": dsschema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project (default — the provider's)."},
			"cluster_id": dsschema.StringAttribute{Required: true, MarkdownDescription: "Id of the `piratetm_kubernetes_cluster`."},
			"api_url":    dsschema.StringAttribute{Computed: true, MarkdownDescription: "Address of the Kubernetes API."},
			"kubeconfig": dsschema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "The kubeconfig (YAML)."},
		},
	}
}

func (d *kubeconfigDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg kubeconfigModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := d.project(ctx, cfg.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	k, err := d.client.GetKubeconfig(ctx, project, cfg.ClusterID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the kubeconfig", err)
		return
	}
	cfg.ProjectID, cfg.APIURL, cfg.Kubeconfig = types.StringValue(project), types.StringValue(k.APIURL), types.StringValue(k.Kubeconfig)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
