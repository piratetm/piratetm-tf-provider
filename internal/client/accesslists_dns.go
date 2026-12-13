package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// ---------------------------------------------------------------- access lists

// AccessListEntry is one entry of an access list.
type AccessListEntry struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Value        string   `json:"value"`
	Comment      string   `json:"comment"`
	Enabled      bool     `json:"enabled"`
	Addresses    []string `json:"addresses"`
	ResolveError string   `json:"resolve_error"`
}

// AccessList is a named set of addresses, networks, servers, countries…
// firewall rules and load balancer routes refer to.
type AccessList struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	Description string            `json:"description"`
	Labels      map[string]string `json:"labels"`
	Revision    int               `json:"revision"`
	UsedBy      int               `json:"used_by"`
	Entries     []AccessListEntry `json:"entries"`
}

// AccessListInput creates or changes a list (description is always written).
type AccessListInput struct {
	Name        string            `json:"name"`
	Kind        string            `json:"kind,omitempty"`
	Description string            `json:"description"`
	Labels      map[string]string `json:"labels"`
}

// AccessListEntryInput creates or changes an entry.
type AccessListEntryInput struct {
	Kind    string `json:"kind"`
	Value   string `json:"value"`
	Comment string `json:"comment"`
	Enabled *bool  `json:"enabled,omitempty"`
}

const wlBase = "/cloud/proxy/whitelists"

// GetAccessList reads a list with its entries.
func (c *Client) GetAccessList(ctx context.Context, project, id string) (AccessList, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: wlBase + "/lists/" + url.PathEscape(id), Project: project})
	if err != nil {
		return AccessList{}, err
	}
	return DecodeObject[AccessList](raw, "list")
}

// CreateAccessList creates a list.
func (c *Client) CreateAccessList(ctx context.Context, project string, in AccessListInput) (AccessList, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: wlBase + "/lists", Body: in, Project: project})
	if err != nil {
		return AccessList{}, err
	}
	return DecodeObject[AccessList](raw, "list")
}

// UpdateAccessList changes a list's name, description and labels.
func (c *Client) UpdateAccessList(ctx context.Context, project, id string, in AccessListInput) error {
	return c.Do(ctx, Request{Method: http.MethodPut, Path: wlBase + "/lists/" + url.PathEscape(id), Body: in, Project: project}, nil)
}

// DeleteAccessList deletes a list nothing uses.
func (c *Client) DeleteAccessList(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: wlBase + "/lists/" + url.PathEscape(id), Project: project}, nil)
}

// AddAccessListEntry adds an entry to a list.
func (c *Client) AddAccessListEntry(ctx context.Context, project, list string, in AccessListEntryInput) (AccessListEntry, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: wlBase + "/lists/" + url.PathEscape(list) + "/entries", Body: in,
		Project: project})
	if err != nil {
		return AccessListEntry{}, err
	}
	return DecodeObject[AccessListEntry](raw, "entry")
}

// UpdateAccessListEntry changes an entry.
func (c *Client) UpdateAccessListEntry(ctx context.Context, project, entry string, in AccessListEntryInput) error {
	return c.Do(ctx, Request{Method: http.MethodPut, Path: wlBase + "/entries/" + url.PathEscape(entry), Body: in, Project: project}, nil)
}

// DeleteAccessListEntry removes an entry.
func (c *Client) DeleteAccessListEntry(ctx context.Context, project, entry string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: wlBase + "/entries/" + url.PathEscape(entry), Project: project}, nil)
}

// ---------------------------------------------------------------- DNS

// DNSAccount is a DNS provider account the customer connected (Cloudflare).
type DNSAccount struct {
	ID       FlexString `json:"id"`
	Provider string     `json:"provider"`
	Name     string     `json:"name"`
	Status   string     `json:"status"`
	Message  string     `json:"message"`
	Zones    int        `json:"zones"`
}

// ListDNSAccounts lists the DNS accounts the customer connected.
func (c *Client) ListDNSAccounts(ctx context.Context, project string) ([]DNSAccount, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/dns/accounts", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[DNSAccount](raw, "accounts")
}

// ConnectDNSAccount connects a Cloudflare account by its API token.
func (c *Client) ConnectDNSAccount(ctx context.Context, project, name, token string) (DNSAccount, error) {
	body := map[string]string{"provider": "cloudflare", "name": name, "api_token": token}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/dns/accounts", Body: body, Project: project})
	if err != nil {
		return DNSAccount{}, err
	}
	return DecodeObject[DNSAccount](raw, "account")
}

// DisconnectDNSAccount disconnects an account: its zones and records leave
// the platform (the provider keeps them).
func (c *Client) DisconnectDNSAccount(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/dns/accounts/" + url.PathEscape(id), Project: project}, nil)
}

// CloudAccount is a cloud account placed into the project (only public fields).
type CloudAccount struct {
	ID       FlexString `json:"id"`
	Name     string     `json:"name"`
	Provider string     `json:"provider"`
}

// ListCloudAccounts lists the accounts placed into the project.
func (c *Client) ListCloudAccounts(ctx context.Context, project string) ([]CloudAccount, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/proxy/cloud-accounts", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[CloudAccount](raw, "accounts")
}

// DNSZone is a DNS zone of the project.
type DNSZone struct {
	ID             FlexString `json:"id"`
	Provider       string     `json:"provider"`
	Name           string     `json:"name"`
	ProviderZoneID string     `json:"provider_zone_id"`
	SyncedAt       string     `json:"synced_at"`
}

// ListDNSZones lists the zones of the project (platform DNS and connected accounts).
func (c *Client) ListDNSZones(ctx context.Context, project string) ([]DNSZone, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/proxy/dns/zones", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[DNSZone](raw, "zones")
}

// DNSZoneInput is a new zone on the platform DNS (PowerDNS).
type DNSZoneInput struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind,omitempty"`
	Nameservers []string `json:"nameservers,omitempty"`
	DNSSEC      bool     `json:"dnssec"`
}

// CreateDNSZone creates a zone on a platform DNS account.
func (c *Client) CreateDNSZone(ctx context.Context, project, account string, in DNSZoneInput) (DNSZone, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/proxy/dns/accounts/" + url.PathEscape(account) + "/zones",
		Body: in, Project: project})
	if err != nil {
		return DNSZone{}, err
	}
	return DecodeObject[DNSZone](raw, "zone")
}

// SetDNSZoneDNSSEC turns DNSSEC of a platform DNS zone on or off.
func (c *Client) SetDNSZoneDNSSEC(ctx context.Context, project, zone string, on bool) error {
	return c.Do(ctx, Request{Method: http.MethodPatch, Path: "/cloud/proxy/dns/zones/" + url.PathEscape(zone) + "/pdns",
		Body: map[string]bool{"dnssec": on}, Project: project}, nil)
}

// DNSZoneSettings is what a platform DNS zone reports about itself.
type DNSZoneSettings struct {
	Zone struct {
		Kind        string   `json:"kind"`
		DNSSEC      bool     `json:"dnssec"`
		Nameservers []string `json:"nameservers"`
	} `json:"zone"`
}

// GetDNSZoneSettings reads a platform DNS zone's settings.
func (c *Client) GetDNSZoneSettings(ctx context.Context, project, zone string) (DNSZoneSettings, error) {
	var out DNSZoneSettings
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/cloud/proxy/dns/zones/" + url.PathEscape(zone) + "/pdns", Project: project}, &out)
	return out, err
}

// DeleteDNSZone deletes a platform DNS zone with its records.
func (c *Client) DeleteDNSZone(ctx context.Context, project, zone string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/proxy/dns/zones/" + url.PathEscape(zone), Project: project}, nil)
}

// DNSRecord is one record set (zone, name, type) with its values.
type DNSRecord struct {
	ID      FlexString `json:"id"`
	ZoneID  FlexString `json:"zone_id"`
	Name    string     `json:"name"`
	Type    string     `json:"type"`
	TTL     int        `json:"ttl"`
	Proxied bool       `json:"proxied"`
	Values  []string   `json:"values"`
	FQDN    string     `json:"fqdn"`
}

// DNSRecordInput creates or changes a record set.
type DNSRecordInput struct {
	Name    string   `json:"name,omitempty"`
	Type    string   `json:"type,omitempty"`
	Values  []string `json:"values"`
	TTL     int      `json:"ttl"`
	Proxied bool     `json:"proxied"`
}

// ListDNSRecords lists the record sets of a zone.
func (c *Client) ListDNSRecords(ctx context.Context, project, zone string) ([]DNSRecord, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/proxy/dns/zones/" + url.PathEscape(zone) + "/records", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[DNSRecord](raw, "records")
}

// CreateDNSRecord creates a record set (an existing one of the same name and
// type is replaced on the platform DNS).
func (c *Client) CreateDNSRecord(ctx context.Context, project, zone string, in DNSRecordInput) (DNSRecord, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/proxy/dns/zones/" + url.PathEscape(zone) + "/records",
		Body: in, Project: project})
	if err != nil {
		return DNSRecord{}, err
	}
	return DecodeObject[DNSRecord](raw, "record")
}

// UpdateDNSRecord replaces the values, TTL and proxying of a record set.
func (c *Client) UpdateDNSRecord(ctx context.Context, project, record string, in DNSRecordInput) error {
	in.Name, in.Type = "", ""
	return c.Do(ctx, Request{Method: http.MethodPut, Path: "/cloud/proxy/dns/records/" + url.PathEscape(record), Body: in, Project: project}, nil)
}

// DeleteDNSRecord deletes a record set.
func (c *Client) DeleteDNSRecord(ctx context.Context, project, record string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/proxy/dns/records/" + url.PathEscape(record), Project: project}, nil)
}

// FQDN joins a record name and its zone ("@" is the apex).
func FQDN(name, zone string) string {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	zone = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(zone)), ".")
	switch {
	case name == "" || name == "@" || name == zone:
		return zone
	case strings.HasSuffix(name, "."+zone):
		return name
	}
	return name + "." + zone
}
