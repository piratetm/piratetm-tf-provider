package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/objectvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerResource(func() resource.Resource { return &databaseClusterResource{} })
	registerDataSource(func() datasource.DataSource { return &databaseCredentialsDataSource{} })
}

var dbEngines = []string{"postgresql", "mysql", "mariadb", "clickhouse", "kafka", "redis", "valkey", "keydb", "rabbitmq",
	"opensearch", "weaviate", "mongodb"}

type databaseClusterResource struct{ base }

type databaseClusterModel struct {
	ID         types.String   `tfsdk:"id"`
	ProjectID  types.String   `tfsdk:"project_id"`
	Name       types.String   `tfsdk:"name"`
	Engine     types.String   `tfsdk:"engine"`
	Version    types.String   `tfsdk:"version"`
	TariffID   types.String   `tfsdk:"tariff_id"`
	Location   types.String   `tfsdk:"location"`
	Nodes      types.Int64    `tfsdk:"nodes"`
	NetworkID  types.String   `tfsdk:"network_id"`
	CPUShare   types.Int64    `tfsdk:"cpu_share"`
	PostgreSQL types.Object   `tfsdk:"postgresql"`
	MySQL      types.Object   `tfsdk:"mysql"`
	Parameters types.Map      `tfsdk:"parameters"`
	Status     types.String   `tfsdk:"status"`
	FullName   types.String   `tfsdk:"full_name"`
	Endpoints  types.List     `tfsdk:"endpoints"`
	CACert     types.String   `tfsdk:"ca_cert"`
	Timeouts   timeouts.Value `tfsdk:"timeouts"`
}

type postgresOptions struct {
	PgBouncer     types.Bool   `tfsdk:"pgbouncer"`
	HAProxy       types.Bool   `tfsdk:"haproxy"`
	Synchronous   types.Bool   `tfsdk:"synchronous"`
	DatabaseName  types.String `tfsdk:"database_name"`
	DatabaseOwner types.String `tfsdk:"database_owner"`
	Extensions    types.Set    `tfsdk:"extensions"`
}

type mysqlOptions struct {
	ProxySQL     types.Bool   `tfsdk:"proxysql"`
	DatabaseName types.String `tfsdk:"database_name"`
	DatabaseUser types.String `tfsdk:"database_user"`
}

var endpointAttrTypes = map[string]attr.Type{
	"kind": types.StringType, "hosts": types.ListType{ElemType: types.StringType}, "port": types.Int64Type,
	"pooled": types.BoolType, "uri": types.StringType,
}

func (r *databaseClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_cluster"
}

func (r *databaseClusterResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")}
	resp.Schema = schema.Schema{
		Blocks: map[string]schema.Block{"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})},
		MarkdownDescription: "A managed database or message broker cluster: PostgreSQL, MySQL, MariaDB, ClickHouse, Kafka, Redis, Valkey, KeyDB, " +
			"RabbitMQ, OpenSearch, Weaviate or MongoDB, on nodes of a tariff in the project's private network. " +
			"Billed by the hour: every node at the tariff's price plus the service fee.\n\n" +
			"In place: `nodes`, `tariff_id` (nodes are resized one by one), `cpu_share`, a minor `version` of the same release " +
			"and `parameters`. Read the accounts with the `piratetm_database_credentials` data source.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("Cluster id (`dbc-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Cluster name: 3–32 lowercase letters, digits and `-`, starting with a letter.",
				Validators:    []validator.String{stringvalidator.RegexMatches(managedName, "use 3–32 lowercase letters, digits and -, starting with a letter")},
				PlanModifiers: replace,
			},
			"engine": schema.StringAttribute{
				Required: true, MarkdownDescription: "Engine: `" + joinCode(dbEngines) + "`.",
				Validators:    []validator.String{stringvalidator.OneOf(dbEngines...)},
				PlanModifiers: replace,
			},
			"version": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Engine version of the catalog (default — the catalog's default). A newer minor version of the same " +
					"release is applied in place; another major version needs a new cluster.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"tariff_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "Tariff of the nodes (`piratetm_tariff` with `service = \"databases\"`). Changed in place.",
			},
			"location": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Location id (default — the tariff's only location).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIf(stateKnown, "Changing it creates a new cluster.", "Changing it creates a new cluster.")},
			},
			"nodes": schema.Int64Attribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Node count (default — the tariff's). Changed in place: nodes are added, or replicas removed.",
				Validators:          []validator.Int64{int64validator.Between(1, 15)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"network_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Private network of the nodes (default — the project network of the location).",
				PlanModifiers: replace,
			},
			"cpu_share": schema.Int64Attribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Guaranteed CPU share of the nodes, 10–100 % (default 100). Changed in place, at most once an hour.",
				Validators:          []validator.Int64{int64validator.Between(10, 100)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"postgresql": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "PostgreSQL settings made with the cluster (engine `postgresql`). Changing them creates a new cluster.",
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplaceIf(objectStateKnown,
					"Changing it creates a new cluster.", "Changing it creates a new cluster.")},
				Validators: []validator.Object{objectvalidator.ConflictsWith(path.MatchRoot("mysql"))},
				Attributes: map[string]schema.Attribute{
					"pgbouncer":      schema.BoolAttribute{Optional: true, MarkdownDescription: "Connection pooler (default `true`)."},
					"haproxy":        schema.BoolAttribute{Optional: true, MarkdownDescription: "HAProxy endpoints for the primary and the replicas (default `true`)."},
					"synchronous":    schema.BoolAttribute{Optional: true, MarkdownDescription: "Synchronous replication (needs 2+ nodes; default `false`)."},
					"database_name":  schema.StringAttribute{Optional: true, MarkdownDescription: "Database made with the cluster."},
					"database_owner": schema.StringAttribute{Optional: true, MarkdownDescription: "Owner role of that database."},
					"extensions": schema.SetAttribute{
						ElementType: types.StringType, Optional: true,
						MarkdownDescription: "Extensions installed with the cluster (`name` or `name@version`).",
					},
				},
			},
			"mysql": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "MySQL / MariaDB settings made with the cluster. Changing them creates a new cluster.",
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplaceIf(objectStateKnown,
					"Changing it creates a new cluster.", "Changing it creates a new cluster.")},
				Attributes: map[string]schema.Attribute{
					"proxysql":      schema.BoolAttribute{Optional: true, MarkdownDescription: "ProxySQL in front of the nodes (default `true`)."},
					"database_name": schema.StringAttribute{Optional: true, MarkdownDescription: "Database made with the cluster."},
					"database_user": schema.StringAttribute{Optional: true, MarkdownDescription: "User owning that database."},
				},
			},
			"parameters": schema.MapAttribute{
				ElementType: types.StringType, Optional: true,
				MarkdownDescription: "Engine settings (PostgreSQL, MySQL, MariaDB), e.g. `{ work_mem = \"16MB\" }`. Changed in place; " +
					"a removed setting returns to the platform default. The engine restarts when a setting needs it.",
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`provisioning`, `ready`, `degraded`, `no_leader`, `offline`, `maintenance`, `failed` or `deleting`.",
			},
			"full_name": computedString("Full name of the cluster on the platform."),
			"endpoints": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "Addresses clients connect to (PostgreSQL: `primary`, `replicas`, … ports).",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"kind":   schema.StringAttribute{Computed: true, MarkdownDescription: "What the endpoint reaches (`primary`, `replicas`, `nodes`, …)."},
					"hosts":  schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Addresses."},
					"port":   schema.Int64Attribute{Computed: true, MarkdownDescription: "Port."},
					"pooled": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether connections go through the pooler."},
					"uri":    schema.StringAttribute{Computed: true, MarkdownDescription: "Connection URI without a password."},
				}},
			},
			"ca_cert": computedString("CA certificate (PEM) the nodes' TLS certificates are signed with."),
		},
	}
}

func joinCode(values []string) string {
	out := ""
	for i, v := range values {
		if i > 0 {
			out += "`, `"
		}
		out += v
	}
	return out
}

func (r *databaseClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <cluster id> or <project id>/<cluster id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

// options builds the engine settings of the order.
func (m *databaseClusterModel) options(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	params := map[string]string{}
	if !m.Parameters.IsNull() && !m.Parameters.IsUnknown() {
		diags.Append(m.Parameters.ElementsAs(ctx, &params, false)...)
	}
	switch {
	case !m.PostgreSQL.IsNull() && !m.PostgreSQL.IsUnknown():
		var pg postgresOptions
		diags.Append(m.PostgreSQL.As(ctx, &pg, objectAsOptions)...)
		out := map[string]any{}
		setBool(out, "pgbouncer", pg.PgBouncer)
		setBool(out, "haproxy", pg.HAProxy)
		setBool(out, "synchronous", pg.Synchronous)
		if pg.DatabaseName.ValueString() != "" {
			out["database"] = map[string]string{"name": pg.DatabaseName.ValueString(), "owner": pg.DatabaseOwner.ValueString()}
		}
		var exts []any
		for _, e := range listStrings(ctx, pg.Extensions, diags) {
			if name, version, ok := cutAt(e); ok {
				exts = append(exts, map[string]string{"name": name, "version": version})
			} else {
				exts = append(exts, e)
			}
		}
		if len(exts) > 0 {
			out["extensions"] = exts
		}
		if len(params) > 0 {
			out["parameters"] = params
		}
		return map[string]any{"postgres": out}
	case !m.MySQL.IsNull() && !m.MySQL.IsUnknown():
		var my mysqlOptions
		diags.Append(m.MySQL.As(ctx, &my, objectAsOptions)...)
		out := map[string]any{}
		setBool(out, "proxysql", my.ProxySQL)
		if my.DatabaseName.ValueString() != "" {
			out["database"] = map[string]string{"name": my.DatabaseName.ValueString(), "user": my.DatabaseUser.ValueString()}
		}
		return map[string]any{"mysql": out}
	case len(params) > 0 && m.Engine.ValueString() == "postgresql":
		return map[string]any{"postgres": map[string]any{"parameters": params}}
	}
	return nil
}

func cutAt(s string) (string, string, bool) {
	for i := len(s) - 1; i > 0; i-- {
		if s[i] == '@' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func setBool(m map[string]any, key string, v types.Bool) {
	if !v.IsNull() && !v.IsUnknown() {
		m[key] = v.ValueBool()
	}
}

func (m *databaseClusterModel) fill(d client.DBDetail) {
	c := d.Cluster
	m.ID = types.StringValue(c.ID)
	m.Name = types.StringValue(c.Name)
	m.Engine = types.StringValue(c.Engine)
	m.Version = types.StringValue(c.Version)
	m.TariffID = keepIfNull(m.TariffID, idOrNull(c.Tariff))
	m.Location = keepIfNull(m.Location, locationOrNull(c.Location))
	if c.DesiredNodes > 0 {
		m.Nodes = types.Int64Value(int64(c.DesiredNodes))
	}
	m.Status = types.StringValue(c.Status)
	m.FullName = types.StringValue(c.FullName)
	m.CACert = types.StringValue(c.CACert)
	eps := make([]attr.Value, 0, len(c.Endpoints))
	for _, e := range c.Endpoints {
		eps = append(eps, types.ObjectValueMust(endpointAttrTypes, map[string]attr.Value{
			"kind": types.StringValue(e.Kind), "hosts": stringList(e.Hosts), "port": types.Int64Value(int64(e.Port)),
			"pooled": types.BoolValue(e.Pooled), "uri": types.StringValue(e.URI),
		}))
	}
	m.Endpoints = types.ListValueMust(types.ObjectType{AttrTypes: endpointAttrTypes}, eps)
}

func (r *databaseClusterResource) reader(project, id string) func(context.Context) (managedState, error) {
	return func(ctx context.Context) (managedState, error) {
		d, err := r.client.GetDBCluster(ctx, project, id)
		if err != nil {
			return managedState{}, err
		}
		return managedState{status: d.Cluster.Status, message: d.Cluster.StatusMessage, op: d.Operation}, nil
	}
}

func (r *databaseClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan databaseClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 60*time.Minute)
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
		"engine": plan.Engine.ValueString()}
	putString(body, "location", plan.Location)
	putString(body, "version", plan.Version)
	putString(body, "network_id", plan.NetworkID)
	putInt(body, "nodes", plan.Nodes)
	putInt(body, "cpu_share", plan.CPUShare)
	if opts := plan.options(ctx, &resp.Diagnostics); opts != nil {
		body["options"] = opts
	}
	if resp.Diagnostics.HasError() {
		return
	}
	raw, err := r.client.OrderManaged(ctx, project, "databases", body)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the database cluster", err)
		return
	}
	var created client.DBDetail
	if err := json.Unmarshal(raw, &created); err != nil || created.Cluster.ID == "" {
		addError(&resp.Diagnostics, "Cannot create the database cluster", fmt.Errorf("the answer names no cluster: %v", err))
		return
	}
	id := created.Cluster.ID
	plan.ProjectID = types.StringValue(project)
	plan.fill(created)
	if plan.CPUShare.IsUnknown() {
		plan.CPUShare = types.Int64Value(100)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
	if err := waitManagedUp(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The database cluster did not become ready", err)
		return
	}
	r.refresh(ctx, project, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// refresh reads the cluster and its CPU share into the model.
func (r *databaseClusterResource) refresh(ctx context.Context, project string, m *databaseClusterModel, diags *diag.Diagnostics) bool {
	d, err := r.client.GetDBCluster(ctx, project, m.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		addError(diags, "Cannot read the database cluster", err)
		return true
	}
	m.fill(d)
	if share, err := r.client.GetManagedCPUShare(ctx, project, "databases", m.ID.ValueString(), ""); err == nil && share.CPUShare > 0 {
		m.CPUShare = types.Int64Value(int64(share.CPUShare))
	} else if m.CPUShare.IsUnknown() {
		m.CPUShare = types.Int64Value(100)
	}
	return true
}

func (r *databaseClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state databaseClusterModel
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

func (r *databaseClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state databaseClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 60*time.Minute)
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
			addError(&resp.Diagnostics, "Cannot change the "+what+" of the database cluster", err)
			return false
		}
		if err := waitManagedOp(ctx, read); err != nil {
			addError(&resp.Diagnostics, "The "+what+" change did not finish", err)
			return false
		}
		return true
	}
	if !plan.TariffID.Equal(state.TariffID) && !state.TariffID.IsNull() {
		if !step("tariff", func() error { return r.client.ChangeDBTariff(ctx, project, id, plan.TariffID.ValueString()) }) {
			return
		}
	}
	if !plan.Nodes.IsUnknown() && !plan.Nodes.Equal(state.Nodes) {
		want, have := int(plan.Nodes.ValueInt64()), int(state.Nodes.ValueInt64())
		if want > have {
			if !step("node count", func() error { return r.client.AddDBNodes(ctx, project, id, want-have) }) {
				return
			}
		}
		for want < have {
			d, err := r.client.GetDBCluster(ctx, project, id)
			if err != nil {
				addError(&resp.Diagnostics, "Cannot read the database cluster", err)
				return
			}
			victim := ""
			// The newest replica goes first.
			nodes := append([]client.DBNode(nil), d.Nodes...)
			sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Name > nodes[j].Name })
			for _, n := range nodes {
				if !d.Primary(n) && n.Status != "removing" {
					victim = n.ID
					break
				}
			}
			if victim == "" {
				resp.Diagnostics.AddError("Cannot remove a node", "Every node left is the primary.")
				return
			}
			if !step("node count", func() error { return r.client.RemoveDBNode(ctx, project, id, victim) }) {
				return
			}
			have--
		}
	}
	if !plan.CPUShare.IsUnknown() && !plan.CPUShare.IsNull() && !plan.CPUShare.Equal(state.CPUShare) {
		if !step("CPU share", func() error {
			return r.client.SetManagedCPUShare(ctx, project, "databases", id, "", int(plan.CPUShare.ValueInt64()))
		}) {
			return
		}
	}
	if !plan.Version.IsUnknown() && !plan.Version.IsNull() && !plan.Version.Equal(state.Version) {
		if !step("version", func() error { return r.client.UpgradeDBCluster(ctx, project, id, plan.Version.ValueString()) }) {
			return
		}
	}
	if !plan.Parameters.Equal(state.Parameters) {
		changed := map[string]string{}
		var want, had map[string]string
		if !plan.Parameters.IsNull() {
			resp.Diagnostics.Append(plan.Parameters.ElementsAs(ctx, &want, false)...)
		}
		if !state.Parameters.IsNull() {
			resp.Diagnostics.Append(state.Parameters.ElementsAs(ctx, &had, false)...)
		}
		for k, v := range want {
			if had[k] != v {
				changed[k] = v
			}
		}
		for k := range had {
			if _, ok := want[k]; !ok {
				changed[k] = "" // back to the default
			}
		}
		if len(changed) > 0 && !step("settings", func() error { return r.client.SetDBParameters(ctx, project, id, changed) }) {
			return
		}
	}
	params := plan.Parameters
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	if !r.refresh(ctx, project, &plan, &resp.Diagnostics) {
		addError(&resp.Diagnostics, "The database cluster is gone", fmt.Errorf("cluster %s", id))
		return
	}
	plan.Parameters = params
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	markManaged(ctx, resp.Private, &resp.Diagnostics)
}

func (r *databaseClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state databaseClusterModel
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
	err := r.client.DeleteDBCluster(ctx, project, id)
	// A delete already running answers 409: keep waiting for it.
	if err != nil && !client.IsNotFound(err) && !client.IsConflict(err) {
		addError(&resp.Diagnostics, "Cannot delete the database cluster", err)
		return
	}
	if err := waitManagedGone(ctx, r.reader(project, id)); err != nil {
		addError(&resp.Diagnostics, "The database cluster was not deleted in time", err)
	}
}

// ---------------------------------------------------------------- credentials

type databaseCredentialsDataSource struct{ dataBase }

type databaseCredentialsModel struct {
	ProjectID         types.String `tfsdk:"project_id"`
	ClusterID         types.String `tfsdk:"cluster_id"`
	SuperuserName     types.String `tfsdk:"superuser_username"`
	SuperuserPassword types.String `tfsdk:"superuser_password"`
	OwnerName         types.String `tfsdk:"owner_username"`
	OwnerPassword     types.String `tfsdk:"owner_password"`
	Database          types.String `tfsdk:"database"`
	CACert            types.String `tfsdk:"ca_cert"`
}

func (d *databaseCredentialsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_credentials"
}

func (d *databaseCredentialsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "The accounts of a managed database cluster: its superuser and the owner of the database made with it. " +
			"Every read is written to the cluster's journal. Values end up in the Terraform state: protect it.",
		Attributes: map[string]dsschema.Attribute{
			"project_id":         dsschema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project (default — the provider's)."},
			"cluster_id":         dsschema.StringAttribute{Required: true, MarkdownDescription: "Id of the `piratetm_database_cluster`."},
			"superuser_username": dsschema.StringAttribute{Computed: true, MarkdownDescription: "Superuser name."},
			"superuser_password": dsschema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Superuser password."},
			"owner_username":     dsschema.StringAttribute{Computed: true, MarkdownDescription: "Owner of the database made with the cluster."},
			"owner_password":     dsschema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Its password."},
			"database":           dsschema.StringAttribute{Computed: true, MarkdownDescription: "Database made with the cluster."},
			"ca_cert":            dsschema.StringAttribute{Computed: true, MarkdownDescription: "CA certificate (PEM)."},
		},
	}
}

func (d *databaseCredentialsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg databaseCredentialsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := d.project(ctx, cfg.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	c, err := d.client.GetDBCredentials(ctx, project, cfg.ClusterID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the accounts of the database cluster", err)
		return
	}
	cfg.ProjectID = types.StringValue(project)
	cfg.SuperuserName, cfg.SuperuserPassword = credPart(c.Superuser, false), credPart(c.Superuser, true)
	if c.Superuser == nil && c.Root != nil {
		cfg.SuperuserName, cfg.SuperuserPassword = credPart(c.Root, false), credPart(c.Root, true)
	}
	cfg.OwnerName, cfg.OwnerPassword = credPart(c.Owner, false), credPart(c.Owner, true)
	cfg.Database, cfg.CACert = types.StringValue(c.Database), types.StringValue(c.CACert)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

func credPart(c *client.Credential, password bool) types.String {
	if c == nil {
		return types.StringValue("")
	}
	if password {
		return types.StringValue(c.Password)
	}
	return types.StringValue(c.Username)
}

// putString and putInt add a known, non-empty value to a request body.
func putString(body map[string]any, key string, v types.String) {
	if !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
		body[key] = v.ValueString()
	}
}

func putInt(body map[string]any, key string, v types.Int64) {
	if !v.IsNull() && !v.IsUnknown() && v.ValueInt64() != 0 {
		body[key] = v.ValueInt64()
	}
}
