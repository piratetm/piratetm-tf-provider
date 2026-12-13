package client

import (
	"context"
	"net/http"
	"net/url"
)

// LocationCPU is a processor the machines of a location run on.
type LocationCPU struct {
	Model string `json:"model"`
	Arch  string `json:"arch"`
}

// Location is a place servers are sold in (a country and a city).
type Location struct {
	ID      string        `json:"id"`
	Country string        `json:"country"`
	City    string        `json:"city"`
	CPUs    []LocationCPU `json:"cpus"`
	Media   []string      `json:"media"`
}

// ListLocations lists the locations of the brand.
func (c *Client) ListLocations(ctx context.Context) ([]Location, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/public/cloud/locations"})
	if err != nil {
		return nil, err
	}
	return DecodeList[Location](raw, "locations")
}

// TariffLocation is a location a tariff is sold in with its price there.
type TariffLocation struct {
	ID                  string  `json:"id"`
	Country             string  `json:"country"`
	City                string  `json:"city"`
	Available           bool    `json:"available"`
	Reason              string  `json:"reason"`
	Currency            string  `json:"currency"`
	MonthlyMinor        FlexInt `json:"monthly_minor"`
	HourlyRateMinor     string  `json:"hourly_rate_minor"`
	FromMonthlyMinor    FlexInt `json:"from_monthly_minor"`
	FromHourlyRateMinor string  `json:"from_hourly_rate_minor"`
	RAMType             string  `json:"ram_type"`
	RAMECC              bool    `json:"ram_ecc"`
}

// Tariff is a size customers order a server or a managed node by.
type Tariff struct {
	ID                  string           `json:"id"`
	Service             string           `json:"service"`
	Name                string           `json:"name"`
	Description         string           `json:"description"`
	Category            string           `json:"category"`
	DiskMedia           string           `json:"disk_media"`
	NodesMin            int              `json:"nodes_min"`
	NodesMax            int              `json:"nodes_max"`
	NodesDefault        int              `json:"nodes_default"`
	CPU                 int              `json:"cpu"`
	RAMMB               int              `json:"ram_mb"`
	RAMGB               float64          `json:"ram_gb"`
	DiskGB              int              `json:"disk_gb"`
	CPUShareMin         int              `json:"cpu_share_min"`
	IPDefault           int              `json:"ip_default"`
	IPMin               int              `json:"ip_min"`
	IPCountries         []string         `json:"ip_countries"`
	Currency            string           `json:"currency"`
	MonthlyMinor        FlexInt          `json:"monthly_minor"`
	NodeHourlyRateMinor string           `json:"node_hourly_rate_minor"`
	FeeHourlyRateMinor  string           `json:"fee_hourly_rate_minor"`
	FeeCurrency         string           `json:"fee_currency"`
	Locations           []TariffLocation `json:"locations"`
}

// ListTariffs lists the tariffs of a service (vps, databases, kubernetes,
// balancers, identity, nfs, vpn, …), optionally of one location.
func (c *Client) ListTariffs(ctx context.Context, project, service, location string) ([]Tariff, error) {
	q := url.Values{}
	if service != "" {
		q.Set("service", service)
	}
	if location != "" {
		q.Set("location", location)
	}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/tariffs", Query: q, Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[Tariff](raw, "tariffs")
}

// Kernel is the kernel a server of an image boots.
type Kernel struct {
	Release     string `json:"release"`
	Version     string `json:"version"`
	OSID        string `json:"os_id"`
	OSVersionID string `json:"os_version_id"`
}

// Image is an operating system a server of a tariff can have in a location.
type Image struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Family   string  `json:"family"`
	Version  string  `json:"version"`
	Kernel   *Kernel `json:"kernel"`
	MinRAMMB int     `json:"min_ram_mb"`
}

// ListImages lists the images a server of the tariff can have in the location.
func (c *Client) ListImages(ctx context.Context, project, location, tariff string) ([]Image, error) {
	q := url.Values{"location": {location}, "tariff": {tariff}}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/images", Query: q, Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[Image](raw, "images")
}

// IPCountry is a country public IPv4 addresses are offered from.
type IPCountry struct {
	Country         string  `json:"country"`
	Currency        string  `json:"currency"`
	MonthlyMinor    FlexInt `json:"monthly_minor"`
	HourlyRateMinor string  `json:"hourly_rate_minor"`
	Available       bool    `json:"available"`
	Waitable        bool    `json:"waitable"`
	Reason          string  `json:"reason"`
}

// ListIPCountries lists the countries of public addresses a new server of the
// location (or an existing server) may get.
func (c *Client) ListIPCountries(ctx context.Context, project, location string, vps string) ([]IPCountry, error) {
	q := url.Values{}
	if location != "" {
		q.Set("location", location)
	}
	if vps != "" {
		q.Set("vps", vps)
	}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/public-ips/countries", Query: q, Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[IPCountry](raw, "countries")
}
