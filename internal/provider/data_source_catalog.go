package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

func init() {
	registerDataSource(func() datasource.DataSource { return &locationsDataSource{} })
	registerDataSource(func() datasource.DataSource { return &locationDataSource{} })
	registerDataSource(func() datasource.DataSource { return &tariffsDataSource{} })
	registerDataSource(func() datasource.DataSource { return &tariffDataSource{} })
	registerDataSource(func() datasource.DataSource { return &imagesDataSource{} })
	registerDataSource(func() datasource.DataSource { return &imageDataSource{} })
	registerDataSource(func() datasource.DataSource { return &ipCountriesDataSource{} })
}

// ---------------------------------------------------------------- locations

var locationAttrTypes = map[string]attr.Type{
	"id": types.StringType, "country": types.StringType, "city": types.StringType,
	"media": types.ListType{ElemType: types.StringType}, "cpu_models": types.ListType{ElemType: types.StringType},
}

func locationObject(l client.Location) types.Object {
	models := make([]string, 0, len(l.CPUs))
	for _, c := range l.CPUs {
		models = append(models, strings.TrimSpace(c.Model+" "+c.Arch))
	}
	return types.ObjectValueMust(locationAttrTypes, map[string]attr.Value{
		"id": types.StringValue(l.ID), "country": types.StringValue(l.Country), "city": types.StringValue(l.City),
		"media": stringList(l.Media), "cpu_models": stringList(models),
	})
}

var locationAttributes = map[string]schema.Attribute{
	"id":         schema.StringAttribute{Computed: true, MarkdownDescription: "Location id: pass it as `location` of other resources."},
	"country":    schema.StringAttribute{Computed: true, MarkdownDescription: "Country (ISO 3166 alpha-2)."},
	"city":       schema.StringAttribute{Computed: true, MarkdownDescription: "City."},
	"media":      schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Disk media the location has (`nvme`, `ssd`, `hdd`)."},
	"cpu_models": schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Processors the servers run on."},
}

type locationsDataSource struct{ dataBase }

type locationsModel struct {
	Country   types.String `tfsdk:"country"`
	Locations types.List   `tfsdk:"locations"`
}

func (d *locationsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_locations"
}

func (d *locationsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The locations servers and clusters can be created in.",
		Attributes: map[string]schema.Attribute{
			"country": schema.StringAttribute{Optional: true, MarkdownDescription: "Only the locations of this country (ISO 3166 alpha-2)."},
			"locations": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The locations.",
				NestedObject: schema.NestedAttributeObject{Attributes: locationAttributes},
			},
		},
	}
}

func (d *locationsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg locationsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListLocations(ctx)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the locations", err)
		return
	}
	var out []attr.Value
	for _, l := range items {
		if c := cfg.Country.ValueString(); c != "" && !strings.EqualFold(c, l.Country) {
			continue
		}
		out = append(out, locationObject(l))
	}
	cfg.Locations = types.ListValueMust(types.ObjectType{AttrTypes: locationAttrTypes}, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

type locationDataSource struct{ dataBase }

type locationModel struct {
	ID        types.String `tfsdk:"id"`
	Country   types.String `tfsdk:"country"`
	City      types.String `tfsdk:"city"`
	Media     types.List   `tfsdk:"media"`
	CPUModels types.List   `tfsdk:"cpu_models"`
}

func (d *locationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_location"
}

func (d *locationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One location, found by its id, or by its country (and city when the country has several).",
		Attributes: map[string]schema.Attribute{
			"id":         schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Location id."},
			"country":    schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Country (ISO 3166 alpha-2)."},
			"city":       schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "City (case-insensitive)."},
			"media":      schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Disk media the location has."},
			"cpu_models": schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Processors the servers run on."},
		},
	}
}

func (d *locationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg locationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if cfg.ID.ValueString() == "" && cfg.Country.ValueString() == "" && cfg.City.ValueString() == "" {
		resp.Diagnostics.AddError("Nothing to search by", "Set id, country or city.")
		return
	}
	items, err := d.client.ListLocations(ctx)
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the locations", err)
		return
	}
	var found []client.Location
	for _, l := range items {
		if id := cfg.ID.ValueString(); id != "" && id != l.ID {
			continue
		}
		if c := cfg.Country.ValueString(); c != "" && !strings.EqualFold(c, l.Country) {
			continue
		}
		if c := cfg.City.ValueString(); c != "" && !strings.EqualFold(c, l.City) {
			continue
		}
		found = append(found, l)
	}
	if len(found) != 1 {
		names := make([]string, 0, len(found))
		for _, l := range found {
			names = append(names, fmt.Sprintf("%s (%s, %s)", l.ID, l.City, l.Country))
		}
		if len(found) == 0 {
			resp.Diagnostics.AddError("No such location", "No location matches; see the piratetm_locations data source.")
		} else {
			resp.Diagnostics.AddError("Several locations match", "Narrow the search: "+strings.Join(names, ", "))
		}
		return
	}
	l := found[0]
	obj := locationObject(l)
	cfg.ID, cfg.Country, cfg.City = types.StringValue(l.ID), types.StringValue(l.Country), types.StringValue(l.City)
	cfg.Media = obj.Attributes()["media"].(types.List)
	cfg.CPUModels = obj.Attributes()["cpu_models"].(types.List)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// ---------------------------------------------------------------- tariffs

var tariffAttrTypes = map[string]attr.Type{
	"id": types.StringType, "service": types.StringType, "name": types.StringType, "description": types.StringType,
	"category": types.StringType, "cpu": types.Int64Type, "ram_mb": types.Int64Type, "disk_gb": types.Int64Type,
	"disk_media": types.StringType, "nodes_min": types.Int64Type, "nodes_max": types.Int64Type, "nodes_default": types.Int64Type,
	"cpu_share_min": types.Int64Type, "ip_min": types.Int64Type, "ip_countries": types.ListType{ElemType: types.StringType},
	"currency": types.StringType, "monthly_minor": types.Int64Type, "locations": types.ListType{ElemType: types.StringType},
}

var tariffAttributes = map[string]schema.Attribute{
	"id":            schema.StringAttribute{Computed: true, MarkdownDescription: "Tariff id: pass it as `tariff_id`."},
	"service":       schema.StringAttribute{Computed: true, MarkdownDescription: "Service the tariff is for."},
	"name":          schema.StringAttribute{Computed: true, MarkdownDescription: "Name."},
	"description":   schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
	"category":      schema.StringAttribute{Computed: true, MarkdownDescription: "`general`, `cpu`, `memory`, `storage` or `gpu`."},
	"cpu":           schema.Int64Attribute{Computed: true, MarkdownDescription: "vCPUs of a server (node)."},
	"ram_mb":        schema.Int64Attribute{Computed: true, MarkdownDescription: "Memory of a server (node), MB."},
	"disk_gb":       schema.Int64Attribute{Computed: true, MarkdownDescription: "System disk of a server (node), GB."},
	"disk_media":    schema.StringAttribute{Computed: true, MarkdownDescription: "Media of the system disk."},
	"nodes_min":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Least nodes of a cluster of the tariff."},
	"nodes_max":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Most nodes of a cluster of the tariff."},
	"nodes_default": schema.Int64Attribute{Computed: true, MarkdownDescription: "Nodes a cluster gets by default."},
	"cpu_share_min": schema.Int64Attribute{Computed: true, MarkdownDescription: "Least guaranteed CPU share a server may be ordered with (100 — whole CPUs only)."},
	"ip_min":        schema.Int64Attribute{Computed: true, MarkdownDescription: "Least public addresses a server of the tariff is ordered with."},
	"ip_countries":  schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Countries its addresses may be of (empty — any)."},
	"currency":      schema.StringAttribute{Computed: true, MarkdownDescription: "Currency of `monthly_minor`."},
	"monthly_minor": schema.Int64Attribute{Computed: true, MarkdownDescription: "Price of a server (node) for 30 days at the cheapest location, minor units (cents)."},
	"locations":     schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Ids of the locations the tariff is sold in now."},
}

func tariffObject(t client.Tariff) types.Object {
	var locs []string
	for _, l := range t.Locations {
		if l.Available {
			locs = append(locs, l.ID)
		}
	}
	ram := int64(t.RAMMB)
	if ram == 0 {
		ram = int64(t.RAMGB * 1024)
	}
	return types.ObjectValueMust(tariffAttrTypes, map[string]attr.Value{
		"id": types.StringValue(t.ID), "service": types.StringValue(t.Service), "name": types.StringValue(t.Name),
		"description": types.StringValue(t.Description), "category": types.StringValue(t.Category),
		"cpu": types.Int64Value(int64(t.CPU)), "ram_mb": types.Int64Value(ram), "disk_gb": types.Int64Value(int64(t.DiskGB)),
		"disk_media": types.StringValue(t.DiskMedia), "nodes_min": types.Int64Value(int64(t.NodesMin)),
		"nodes_max": types.Int64Value(int64(t.NodesMax)), "nodes_default": types.Int64Value(int64(t.NodesDefault)),
		"cpu_share_min": types.Int64Value(int64(max(t.CPUShareMin, 0))), "ip_min": types.Int64Value(int64(t.IPMin)),
		"ip_countries": stringList(t.IPCountries), "currency": types.StringValue(t.Currency),
		"monthly_minor": types.Int64Value(int64(t.MonthlyMinor)), "locations": stringList(locs),
	})
}

const serviceDescription = "Service: `vps`, `databases`, `kubernetes`, `balancers`, `identity`, `nfs`, `vpn`, `vault`, `crowdsec`."

type tariffsDataSource struct{ dataBase }

type tariffsModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	Service   types.String `tfsdk:"service"`
	Location  types.String `tfsdk:"location"`
	Tariffs   types.List   `tfsdk:"tariffs"`
}

func (d *tariffsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tariffs"
}

func (d *tariffsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The tariffs (sizes) of a service the account can order, cheapest first.",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{Optional: true, MarkdownDescription: "Project whose prices are listed (default — the provider's)."},
			"service":    schema.StringAttribute{Required: true, MarkdownDescription: serviceDescription},
			"location":   schema.StringAttribute{Optional: true, MarkdownDescription: "Only the tariffs sold in this location."},
			"tariffs": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The tariffs.",
				NestedObject: schema.NestedAttributeObject{Attributes: tariffAttributes},
			},
		},
	}
}

func (d *tariffsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg tariffsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListTariffs(ctx, cfg.ProjectID.ValueString(), cfg.Service.ValueString(), cfg.Location.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the tariffs", err)
		return
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].MonthlyMinor < items[j].MonthlyMinor })
	out := make([]attr.Value, 0, len(items))
	for _, t := range items {
		out = append(out, tariffObject(t))
	}
	cfg.Tariffs = types.ListValueMust(types.ObjectType{AttrTypes: tariffAttrTypes}, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

type tariffDataSource struct{ dataBase }

type tariffModel struct {
	ProjectID    types.String `tfsdk:"project_id"`
	Service      types.String `tfsdk:"service"`
	Location     types.String `tfsdk:"location"`
	Name         types.String `tfsdk:"name"`
	MinCPU       types.Int64  `tfsdk:"min_cpu"`
	MinRAMMB     types.Int64  `tfsdk:"min_ram_mb"`
	MinDiskGB    types.Int64  `tfsdk:"min_disk_gb"`
	ID           types.String `tfsdk:"id"`
	Description  types.String `tfsdk:"description"`
	Category     types.String `tfsdk:"category"`
	CPU          types.Int64  `tfsdk:"cpu"`
	RAMMB        types.Int64  `tfsdk:"ram_mb"`
	DiskGB       types.Int64  `tfsdk:"disk_gb"`
	NodesMin     types.Int64  `tfsdk:"nodes_min"`
	NodesMax     types.Int64  `tfsdk:"nodes_max"`
	NodesDefault types.Int64  `tfsdk:"nodes_default"`
	CPUShareMin  types.Int64  `tfsdk:"cpu_share_min"`
	IPMin        types.Int64  `tfsdk:"ip_min"`
	Currency     types.String `tfsdk:"currency"`
	MonthlyMinor types.Int64  `tfsdk:"monthly_minor"`
}

func (d *tariffDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tariff"
}

func (d *tariffDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One tariff of a service: the one with this exact name, or the cheapest one with at least the size asked " +
			"(`min_cpu`, `min_ram_mb`, `min_disk_gb`).",
		Attributes: map[string]schema.Attribute{
			"project_id":    schema.StringAttribute{Optional: true, MarkdownDescription: "Project whose prices are read (default — the provider's)."},
			"service":       schema.StringAttribute{Required: true, MarkdownDescription: serviceDescription},
			"location":      schema.StringAttribute{Optional: true, MarkdownDescription: "Only a tariff sold in this location."},
			"name":          schema.StringAttribute{Optional: true, MarkdownDescription: "Exact name (case-insensitive)."},
			"min_cpu":       schema.Int64Attribute{Optional: true, MarkdownDescription: "At least this many vCPUs."},
			"min_ram_mb":    schema.Int64Attribute{Optional: true, MarkdownDescription: "At least this much memory, MB."},
			"min_disk_gb":   schema.Int64Attribute{Optional: true, MarkdownDescription: "At least this much disk, GB."},
			"id":            schema.StringAttribute{Computed: true, MarkdownDescription: "Tariff id: pass it as `tariff_id`."},
			"description":   schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
			"category":      schema.StringAttribute{Computed: true, MarkdownDescription: "Category."},
			"cpu":           schema.Int64Attribute{Computed: true, MarkdownDescription: "vCPUs."},
			"ram_mb":        schema.Int64Attribute{Computed: true, MarkdownDescription: "Memory, MB."},
			"disk_gb":       schema.Int64Attribute{Computed: true, MarkdownDescription: "System disk, GB."},
			"nodes_min":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Least nodes of a cluster."},
			"nodes_max":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Most nodes of a cluster."},
			"nodes_default": schema.Int64Attribute{Computed: true, MarkdownDescription: "Nodes a cluster gets by default."},
			"cpu_share_min": schema.Int64Attribute{Computed: true, MarkdownDescription: "Least guaranteed CPU share."},
			"ip_min":        schema.Int64Attribute{Computed: true, MarkdownDescription: "Least public addresses a server is ordered with."},
			"currency":      schema.StringAttribute{Computed: true, MarkdownDescription: "Currency of `monthly_minor`."},
			"monthly_minor": schema.Int64Attribute{Computed: true, MarkdownDescription: "Price for 30 days at the cheapest location, minor units."},
		},
	}
}

func (d *tariffDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg tariffModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListTariffs(ctx, cfg.ProjectID.ValueString(), cfg.Service.ValueString(), cfg.Location.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the tariffs", err)
		return
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].MonthlyMinor < items[j].MonthlyMinor })
	var chosen *client.Tariff
	for i := range items {
		t := items[i]
		ram := int64(t.RAMMB)
		if ram == 0 {
			ram = int64(t.RAMGB * 1024)
		}
		switch {
		case cfg.Name.ValueString() != "" && !strings.EqualFold(cfg.Name.ValueString(), t.Name),
			int64(t.CPU) < cfg.MinCPU.ValueInt64(), ram < cfg.MinRAMMB.ValueInt64(), int64(t.DiskGB) < cfg.MinDiskGB.ValueInt64():
			continue
		}
		chosen = &t
		break
	}
	if chosen == nil {
		resp.Diagnostics.AddError("No such tariff", "No tariff of the service matches; see the piratetm_tariffs data source.")
		return
	}
	obj := tariffObject(*chosen).Attributes()
	cfg.ID = types.StringValue(chosen.ID)
	cfg.Name = types.StringValue(chosen.Name)
	cfg.Description = obj["description"].(types.String)
	cfg.Category = obj["category"].(types.String)
	cfg.CPU, cfg.RAMMB, cfg.DiskGB = obj["cpu"].(types.Int64), obj["ram_mb"].(types.Int64), obj["disk_gb"].(types.Int64)
	cfg.NodesMin, cfg.NodesMax, cfg.NodesDefault = obj["nodes_min"].(types.Int64), obj["nodes_max"].(types.Int64), obj["nodes_default"].(types.Int64)
	cfg.CPUShareMin, cfg.IPMin = obj["cpu_share_min"].(types.Int64), obj["ip_min"].(types.Int64)
	cfg.Currency, cfg.MonthlyMinor = obj["currency"].(types.String), obj["monthly_minor"].(types.Int64)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// ---------------------------------------------------------------- images

var imageAttrTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "family": types.StringType, "version": types.StringType,
	"min_ram_mb": types.Int64Type, "windows": types.BoolType,
}

var imageAttributes = map[string]schema.Attribute{
	"id":         schema.StringAttribute{Computed: true, MarkdownDescription: "Image id: pass it as `image`."},
	"name":       schema.StringAttribute{Computed: true, MarkdownDescription: "Name."},
	"family":     schema.StringAttribute{Computed: true, MarkdownDescription: "Family (`debian`, `ubuntu`, `windows`, …)."},
	"version":    schema.StringAttribute{Computed: true, MarkdownDescription: "Version (`13`, `24.04`, `Server 2025`)."},
	"min_ram_mb": schema.Int64Attribute{Computed: true, MarkdownDescription: "Least memory of a server of the image, MB (0 — any)."},
	"windows":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it is a Windows system."},
}

func isWindows(img client.Image) bool {
	return strings.Contains(strings.ToLower(img.Family+" "+img.Name), "windows")
}

func imageObject(img client.Image) types.Object {
	return types.ObjectValueMust(imageAttrTypes, map[string]attr.Value{
		"id": types.StringValue(img.ID), "name": types.StringValue(img.Name), "family": types.StringValue(img.Family),
		"version": types.StringValue(img.Version), "min_ram_mb": types.Int64Value(int64(img.MinRAMMB)),
		"windows": types.BoolValue(isWindows(img)),
	})
}

type imagesDataSource struct{ dataBase }

type imagesModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	Location  types.String `tfsdk:"location"`
	TariffID  types.String `tfsdk:"tariff_id"`
	Images    types.List   `tfsdk:"images"`
}

func (d *imagesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_images"
}

func (d *imagesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The operating systems a server of a tariff can have in a location.",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{Optional: true, MarkdownDescription: "Project (default — the provider's)."},
			"location":   schema.StringAttribute{Required: true, MarkdownDescription: "Location id."},
			"tariff_id":  schema.StringAttribute{Required: true, MarkdownDescription: "VPS tariff id."},
			"images": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The images.",
				NestedObject: schema.NestedAttributeObject{Attributes: imageAttributes},
			},
		},
	}
}

func (d *imagesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg imagesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListImages(ctx, cfg.ProjectID.ValueString(), cfg.Location.ValueString(), cfg.TariffID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the images", err)
		return
	}
	out := make([]attr.Value, 0, len(items))
	for _, img := range items {
		out = append(out, imageObject(img))
	}
	cfg.Images = types.ListValueMust(types.ObjectType{AttrTypes: imageAttrTypes}, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

type imageDataSource struct{ dataBase }

type imageModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	Location  types.String `tfsdk:"location"`
	TariffID  types.String `tfsdk:"tariff_id"`
	Family    types.String `tfsdk:"family"`
	Version   types.String `tfsdk:"version"`
	NameRegex types.String `tfsdk:"name"`
	ID        types.String `tfsdk:"id"`
	FullName  types.String `tfsdk:"full_name"`
	Windows   types.Bool   `tfsdk:"windows"`
	MinRAMMB  types.Int64  `tfsdk:"min_ram_mb"`
}

func (d *imageDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_image"
}

func (d *imageDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One operating system a server of a tariff can have in a location, found by family and version " +
			"(the newest version of the family when the version is left out).",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{Optional: true, MarkdownDescription: "Project (default — the provider's)."},
			"location":   schema.StringAttribute{Required: true, MarkdownDescription: "Location id."},
			"tariff_id":  schema.StringAttribute{Required: true, MarkdownDescription: "VPS tariff id."},
			"family":     schema.StringAttribute{Optional: true, MarkdownDescription: "Family, e.g. `debian`, `ubuntu`, `windows` (case-insensitive)."},
			"version":    schema.StringAttribute{Optional: true, MarkdownDescription: "Exact version, e.g. `13` or `24.04`."},
			"name":       schema.StringAttribute{Optional: true, MarkdownDescription: "Part of the name (case-insensitive), e.g. `Debian 13`."},
			"id":         schema.StringAttribute{Computed: true, MarkdownDescription: "Image id: pass it as `image`."},
			"full_name":  schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the image."},
			"windows":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it is a Windows system."},
			"min_ram_mb": schema.Int64Attribute{Computed: true, MarkdownDescription: "Least memory of a server of the image, MB."},
		},
	}
}

func (d *imageDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg imageModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListImages(ctx, cfg.ProjectID.ValueString(), cfg.Location.ValueString(), cfg.TariffID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the images", err)
		return
	}
	var found []client.Image
	for _, img := range items {
		if f := cfg.Family.ValueString(); f != "" && !strings.EqualFold(f, img.Family) &&
			!strings.HasPrefix(strings.ToLower(img.Name), strings.ToLower(f)) {
			continue
		}
		if v := cfg.Version.ValueString(); v != "" && !strings.EqualFold(v, img.Version) {
			continue
		}
		if n := cfg.NameRegex.ValueString(); n != "" && !strings.Contains(strings.ToLower(img.Name), strings.ToLower(n)) {
			continue
		}
		found = append(found, img)
	}
	if len(found) == 0 {
		resp.Diagnostics.AddError("No such image", "No image of the tariff in the location matches; see the piratetm_images data source.")
		return
	}
	// The newest version first.
	sort.SliceStable(found, func(i, j int) bool { return versionLess(found[j].Version, found[i].Version) })
	img := found[0]
	cfg.ID, cfg.FullName = types.StringValue(img.ID), types.StringValue(img.Name)
	cfg.Windows, cfg.MinRAMMB = types.BoolValue(isWindows(img)), types.Int64Value(int64(img.MinRAMMB))
	if cfg.Family.IsNull() {
		cfg.Family = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// versionLess orders versions by their numeric parts ("9" < "13", "22.04" < "24.04").
func versionLess(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	if len(pa) != len(pb) {
		return len(pa) < len(pb)
	}
	return a < b
}

func versionParts(v string) []int {
	var out []int
	n, in := 0, false
	for _, r := range v {
		if r >= '0' && r <= '9' {
			n, in = n*10+int(r-'0'), true
			continue
		}
		if in {
			out = append(out, n)
			n, in = 0, false
		}
	}
	if in {
		out = append(out, n)
	}
	return out
}

// ---------------------------------------------------------------- public IP countries

var ipCountryAttrTypes = map[string]attr.Type{
	"country": types.StringType, "available": types.BoolType, "waitable": types.BoolType,
	"currency": types.StringType, "monthly_minor": types.Int64Type,
}

type ipCountriesDataSource struct{ dataBase }

type ipCountriesModel struct {
	ProjectID types.String `tfsdk:"project_id"`
	Location  types.String `tfsdk:"location"`
	VPSID     types.String `tfsdk:"vps_id"`
	Countries types.List   `tfsdk:"countries"`
}

func (d *ipCountriesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_public_ip_countries"
}

func (d *ipCountriesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The countries of the public IPv4 addresses a new server of a location, or an existing server, may get, with their prices.",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{Optional: true, MarkdownDescription: "Project (default — the provider's)."},
			"location":   schema.StringAttribute{Optional: true, MarkdownDescription: "For a new server of this location."},
			"vps_id":     schema.StringAttribute{Optional: true, MarkdownDescription: "For this existing server."},
			"countries": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The countries.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"country":       schema.StringAttribute{Computed: true, MarkdownDescription: "Country (ISO 3166 alpha-2)."},
					"available":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether an address is free now."},
					"waitable":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether one can be waited for when none is free."},
					"currency":      schema.StringAttribute{Computed: true, MarkdownDescription: "Currency of the price."},
					"monthly_minor": schema.Int64Attribute{Computed: true, MarkdownDescription: "Price of an address for 30 days, minor units."},
				}},
			},
		},
	}
}

func (d *ipCountriesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg ipCountriesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListIPCountries(ctx, cfg.ProjectID.ValueString(), cfg.Location.ValueString(), cfg.VPSID.ValueString())
	if err != nil {
		addError(&resp.Diagnostics, "Cannot list the countries of public addresses", err)
		return
	}
	out := make([]attr.Value, 0, len(items))
	for _, c := range items {
		out = append(out, types.ObjectValueMust(ipCountryAttrTypes, map[string]attr.Value{
			"country": types.StringValue(c.Country), "available": types.BoolValue(c.Available), "waitable": types.BoolValue(c.Waitable),
			"currency": types.StringValue(c.Currency), "monthly_minor": types.Int64Value(int64(c.MonthlyMinor)),
		}))
	}
	cfg.Countries = types.ListValueMust(types.ObjectType{AttrTypes: ipCountryAttrTypes}, out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
