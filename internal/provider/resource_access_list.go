package provider

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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

func init() { registerResource(func() resource.Resource { return &accessListResource{} }) }

type accessListResource struct{ base }

type accessListModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	Name        types.String `tfsdk:"name"`
	Kind        types.String `tfsdk:"kind"`
	Description types.String `tfsdk:"description"`
	Labels      types.Map    `tfsdk:"labels"`
	Entries     types.Set    `tfsdk:"entries"`
	Addresses   types.List   `tfsdk:"addresses"`
	Revision    types.Int64  `tfsdk:"revision"`
}

type accessListEntryModel struct {
	Kind    types.String `tfsdk:"kind"`
	Value   types.String `tfsdk:"value"`
	Comment types.String `tfsdk:"comment"`
}

var accessListEntryType = map[string]attr.Type{"kind": types.StringType, "value": types.StringType, "comment": types.StringType}

var entryKinds = []string{"ip", "cidr", "range", "resource", "network", "public_ip", "country", "continent", "city", "asn", "list"}

func (r *accessListResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_list"
}

func (r *accessListResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A named list of addresses, networks, servers, countries or other lists. Firewall rules (`access_list_ids`) " +
			"and load balancer routes refer to it; when its entries change, every rule using it is updated by the platform.\n\n" +
			"Firewall rules use only the addresses a list resolves to: country, city and ASN entries are for load balancers.",
		Attributes: map[string]schema.Attribute{
			"id":         idAttribute("List id (`wl-…`)."),
			"project_id": projectAttribute(),
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "List name, unique in the project.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"kind": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("allow"),
				MarkdownDescription: "`allow` (default) or `deny`: what consumers do with matching traffic.",
				Validators:          []validator.String{stringvalidator.OneOf("allow", "deny")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"description": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "Description.",
			},
			"labels": schema.MapAttribute{
				ElementType: types.StringType, Optional: true, MarkdownDescription: "Free-form labels.",
			},
			"entries": schema.SetNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Entries of the list (at most 2000).",
				Validators:          []validator.Set{setvalidator.SizeAtMost(2000)},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"kind": schema.StringAttribute{
						Required: true,
						MarkdownDescription: "`ip`, `cidr`, `range` (`a-b`), `resource` (`vps:<server_id>`), `network`, `public_ip`, " +
							"`country` (ISO codes), `continent`, `city`, `asn` (`AS123`) or `list` (another list id).",
						Validators: []validator.String{stringvalidator.OneOf(entryKinds...)},
					},
					"value": schema.StringAttribute{Required: true, MarkdownDescription: "The address, network, reference or code."},
					"comment": schema.StringAttribute{
						Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "Comment.",
					},
				}},
			},
			"addresses": schema.ListAttribute{
				ElementType: types.StringType, Computed: true,
				MarkdownDescription: "Addresses (CIDR blocks) the list resolves to now.",
			},
			"revision": schema.Int64Attribute{Computed: true, MarkdownDescription: "Grows every time what the list resolves to changes."},
		},
	}
}

func (r *accessListResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, parts, err := importParts(req.ID, 1)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", err.Error()+"\n\nUse <list id> or <project id>/<list id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), optString(project))...)
}

// normalizeEntry is the form the platform stores an entry value in, so a
// configured value and the stored one compare equal.
func normalizeEntry(kind, value string) string {
	v := strings.TrimSpace(value)
	switch kind {
	case "ip", "public_ip":
		if ip := net.ParseIP(v); ip != nil {
			return ip.String()
		}
		if _, n, err := net.ParseCIDR(v); err == nil {
			return n.String()
		}
	case "cidr":
		if _, n, err := net.ParseCIDR(v); err == nil {
			return n.String()
		}
	case "country", "continent":
		parts := strings.FieldsFunc(strings.ToUpper(v), func(r rune) bool { return r == ',' || r == ' ' })
		sort.Strings(parts)
		return strings.Join(parts, ",")
	case "asn":
		v = strings.ToUpper(v)
		if !strings.HasPrefix(v, "AS") {
			v = "AS" + v
		}
		return v
	case "city":
		return strings.ToLower(v)
	}
	return v
}

func entryKey(kind, value string) string { return kind + "\x00" + normalizeEntry(kind, value) }

func (m *accessListModel) entries(ctx context.Context, diags *diag.Diagnostics) []accessListEntryModel {
	if m.Entries.IsNull() || m.Entries.IsUnknown() {
		return nil
	}
	var out []accessListEntryModel
	diags.Append(m.Entries.ElementsAs(ctx, &out, false)...)
	return out
}

func (m *accessListModel) labels(ctx context.Context, diags *diag.Diagnostics) map[string]string {
	out := map[string]string{}
	if !m.Labels.IsNull() && !m.Labels.IsUnknown() {
		diags.Append(m.Labels.ElementsAs(ctx, &out, false)...)
	}
	return out
}

// fill copies the list; entries keep their configured spelling when the
// platform stores an equivalent one.
func (m *accessListModel) fill(ctx context.Context, l client.AccessList, diags *diag.Diagnostics) {
	m.ID = types.StringValue(l.ID)
	m.Name = types.StringValue(l.Name)
	m.Kind = types.StringValue(l.Kind)
	m.Description = types.StringValue(l.Description)
	if len(l.Labels) > 0 || !m.Labels.IsNull() {
		elems := map[string]attr.Value{}
		for k, v := range l.Labels {
			elems[k] = types.StringValue(v)
		}
		m.Labels = types.MapValueMust(types.StringType, elems)
	}
	spelled := map[string]string{}
	for _, e := range m.entries(ctx, diags) {
		spelled[entryKey(e.Kind.ValueString(), e.Value.ValueString())] = e.Value.ValueString()
	}
	var entries []attr.Value
	var addresses []string
	for _, e := range l.Entries {
		value := e.Value
		if s, ok := spelled[entryKey(e.Kind, e.Value)]; ok {
			value = s
		}
		entries = append(entries, types.ObjectValueMust(accessListEntryType, map[string]attr.Value{
			"kind": types.StringValue(e.Kind), "value": types.StringValue(value), "comment": types.StringValue(e.Comment),
		}))
		addresses = append(addresses, e.Addresses...)
	}
	if len(entries) == 0 && m.Entries.IsNull() {
		m.Entries = types.SetNull(types.ObjectType{AttrTypes: accessListEntryType})
	} else {
		m.Entries = types.SetValueMust(types.ObjectType{AttrTypes: accessListEntryType}, entries)
	}
	sort.Strings(addresses)
	m.Addresses = stringList(addresses)
	m.Revision = types.Int64Value(int64(l.Revision))
}

// syncEntries makes the list's entries the wanted ones.
func (r *accessListResource) syncEntries(ctx context.Context, project string, l client.AccessList, want []accessListEntryModel) error {
	have := map[string]client.AccessListEntry{}
	for _, e := range l.Entries {
		have[entryKey(e.Kind, e.Value)] = e
	}
	wanted := map[string]bool{}
	for _, e := range want {
		key := entryKey(e.Kind.ValueString(), e.Value.ValueString())
		wanted[key] = true
		cur, ok := have[key]
		switch {
		case !ok:
			if _, err := r.client.AddAccessListEntry(ctx, project, l.ID, client.AccessListEntryInput{Kind: e.Kind.ValueString(),
				Value: e.Value.ValueString(), Comment: e.Comment.ValueString()}); err != nil {
				return fmt.Errorf("entry %s %s: %w", e.Kind.ValueString(), e.Value.ValueString(), err)
			}
		case cur.Comment != e.Comment.ValueString():
			if err := r.client.UpdateAccessListEntry(ctx, project, cur.ID, client.AccessListEntryInput{Comment: e.Comment.ValueString()}); err != nil {
				return fmt.Errorf("entry %s %s: %w", e.Kind.ValueString(), e.Value.ValueString(), err)
			}
		}
	}
	for key, e := range have {
		if !wanted[key] {
			if err := r.client.DeleteAccessListEntry(ctx, project, e.ID); err != nil && !client.IsNotFound(err) {
				return fmt.Errorf("entry %s %s: %w", e.Kind, e.Value, err)
			}
		}
	}
	return nil
}

func (r *accessListResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan accessListModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, plan.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	l, err := r.client.CreateAccessList(ctx, project, client.AccessListInput{Name: plan.Name.ValueString(), Kind: plan.Kind.ValueString(),
		Description: plan.Description.ValueString(), Labels: plan.labels(ctx, &resp.Diagnostics)})
	if err != nil {
		addError(&resp.Diagnostics, "Cannot create the access list", err)
		return
	}
	plan.ProjectID = types.StringValue(project)
	plan.ID = types.StringValue(l.ID)
	want := plan.entries(ctx, &resp.Diagnostics)
	if err := r.syncEntries(ctx, project, l, want); err != nil {
		// The list exists: keep it in the state, the next apply finishes the entries.
		plan.Addresses, plan.Revision = stringList(nil), types.Int64Value(0)
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		addError(&resp.Diagnostics, "Cannot add the entries of the access list", err)
		return
	}
	cur, err := r.client.GetAccessList(ctx, project, l.ID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the access list", err)
		return
	}
	plan.fill(ctx, cur, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *accessListResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state accessListModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.project(ctx, state.ProjectID)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot resolve the project", err)
		return
	}
	l, err := r.client.GetAccessList(ctx, project, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the access list", err)
		return
	}
	state.ProjectID = types.StringValue(project)
	state.fill(ctx, l, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *accessListResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state accessListModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, id := state.ProjectID.ValueString(), state.ID.ValueString()
	if !plan.Name.Equal(state.Name) || !plan.Description.Equal(state.Description) || !plan.Labels.Equal(state.Labels) {
		if err := r.client.UpdateAccessList(ctx, project, id, client.AccessListInput{Name: plan.Name.ValueString(),
			Description: plan.Description.ValueString(), Labels: plan.labels(ctx, &resp.Diagnostics)}); err != nil {
			addError(&resp.Diagnostics, "Cannot change the access list", err)
			return
		}
	}
	l, err := r.client.GetAccessList(ctx, project, id)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot read the access list", err)
		return
	}
	if err := r.syncEntries(ctx, project, l, plan.entries(ctx, &resp.Diagnostics)); err != nil {
		addError(&resp.Diagnostics, "Cannot change the entries of the access list", err)
		return
	}
	if l, err = r.client.GetAccessList(ctx, project, id); err != nil {
		addError(&resp.Diagnostics, "Cannot read the access list", err)
		return
	}
	plan.ID, plan.ProjectID = state.ID, state.ProjectID
	plan.fill(ctx, l, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *accessListResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state accessListModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteAccessList(ctx, state.ProjectID.ValueString(), state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addError(&resp.Diagnostics, "Cannot delete the access list", err)
	}
}
