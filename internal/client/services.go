package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// ---------------------------------------------------------------- identity

// IdentityEndpoints are the addresses of an identity provider.
type IdentityEndpoints struct {
	Issuer       string `json:"issuer"`
	Discovery    string `json:"discovery"`
	AdminConsole string `json:"admin_console"`
	LDAPS        string `json:"ldaps"`
	LDAP         string `json:"ldap"`
	BaseDN       string `json:"base_dn"`
}

// IdentityCluster is a managed identity provider (Keycloak, authentik, OpenLDAP).
type IdentityCluster struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Engine        string             `json:"engine"`
	Version       string             `json:"version"`
	Status        string             `json:"status"`
	StatusMessage string             `json:"status_message"`
	NodesTarget   int                `json:"nodes_target"`
	DesiredNodes  int                `json:"desired_nodes"`
	ClientURL     string             `json:"client_url"`
	NetworkID     string             `json:"network_id"`
	CACert        string             `json:"ca_cert"`
	Endpoints     *IdentityEndpoints `json:"endpoints"`
	Tariff        *IDName            `json:"tariff"`
	Location      *Location          `json:"location"`
	Spec          struct {
		Options map[string]any `json:"options"`
	} `json:"spec"`
}

// IdentityNode is a node of an identity provider.
type IdentityNode struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Database bool   `json:"database"`
}

// IdentityDetail is an identity provider with its nodes and operation.
type IdentityDetail struct {
	Cluster   IdentityCluster   `json:"cluster"`
	Nodes     []IdentityNode    `json:"nodes"`
	Operation *ManagedOperation `json:"operation"`
}

const idcBase = "/cloud/proxy/identity-clusters/clusters/"

// GetIdentityCluster reads an identity provider.
func (c *Client) GetIdentityCluster(ctx context.Context, project, id string) (IdentityDetail, error) {
	var out IdentityDetail
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: idcBase + url.PathEscape(id), Project: project}, &out)
	return out, err
}

// DeleteIdentityCluster deletes an identity provider with its data.
func (c *Client) DeleteIdentityCluster(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/identity/clusters/" + url.PathEscape(id), Project: project}, nil)
}

// AddIdentityNodes adds nodes to an identity provider.
func (c *Client) AddIdentityNodes(ctx context.Context, project, id string, count int) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/identity/clusters/" + url.PathEscape(id) + "/nodes",
		Body: map[string]int{"count": count}, Project: project}, nil)
}

// RemoveIdentityNode removes a node of an identity provider.
func (c *Client) RemoveIdentityNode(ctx context.Context, project, id, node string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/identity/clusters/" + url.PathEscape(id) + "/nodes/" + url.PathEscape(node),
		Project: project}, nil)
}

// SetIdentityDisplayName changes the title of the sign-in pages.
func (c *Client) SetIdentityDisplayName(ctx context.Context, project, id, name string) error {
	return c.Do(ctx, Request{Method: http.MethodPatch, Path: idcBase + url.PathEscape(id), Body: map[string]string{"display_name": name},
		Project: project}, nil)
}

// UpgradeIdentityCluster upgrades the engine.
func (c *Client) UpgradeIdentityCluster(ctx context.Context, project, id, version string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: idcBase + url.PathEscape(id) + "/upgrade",
		Body: map[string]string{"version": version}, Project: project}, nil)
}

// IdentityCredentials are the administrator's credentials (sensitive).
type IdentityCredentials struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	Realm    string `json:"realm"`
	BindDN   string `json:"bind_dn"`
}

// GetIdentityCredentials reads the administrator's credentials (journaled).
func (c *Client) GetIdentityCredentials(ctx context.Context, project, id string) (IdentityCredentials, error) {
	var out IdentityCredentials
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: idcBase + url.PathEscape(id) + "/credentials", Project: project}, &out)
	return out, err
}

// ---------------------------------------------------------------- CrowdSec

// CrowdSecCluster is a managed CrowdSec Local API.
type CrowdSecCluster struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Version       string    `json:"version"`
	Status        string    `json:"status"`
	StatusMessage string    `json:"status_message"`
	LAPIURLs      []string  `json:"lapi_urls"`
	CACert        string    `json:"ca_cert"`
	Tariff        *IDName   `json:"tariff"`
	Location      *Location `json:"location"`
	Spec          struct {
		Profiles struct {
			BanDuration string `json:"ban_duration"`
			MaxDuration string `json:"max_duration"`
			Escalate    bool   `json:"escalate"`
			Simulation  bool   `json:"simulation"`
		} `json:"profiles"`
		Community struct {
			Enabled bool `json:"enabled"`
		} `json:"community"`
		Hub struct {
			Collections []string `json:"collections"`
			AutoUpdate  bool     `json:"auto_update"`
			UpdateHour  int      `json:"update_hour"`
		} `json:"hub"`
		Options struct {
			AllowProjectMachines bool `json:"allow_project_machines"`
		} `json:"options"`
	} `json:"spec"`
}

// CrowdSecDetail is a CrowdSec cluster with its operation.
type CrowdSecDetail struct {
	Cluster   CrowdSecCluster   `json:"cluster"`
	Operation *ManagedOperation `json:"operation"`
}

const cscBase = "/cloud/proxy/crowdsec-clusters/clusters/"

// GetCrowdSecCluster reads a CrowdSec cluster.
func (c *Client) GetCrowdSecCluster(ctx context.Context, project, id string) (CrowdSecDetail, error) {
	var out CrowdSecDetail
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: cscBase + url.PathEscape(id), Project: project}, &out)
	return out, err
}

// DeleteCrowdSecCluster deletes a CrowdSec cluster.
func (c *Client) DeleteCrowdSecCluster(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: cscBase + url.PathEscape(id), Project: project}, nil)
}

// SetCrowdSecSettings merges ban policy and community settings.
func (c *Client) SetCrowdSecSettings(ctx context.Context, project, id string, body map[string]any) error {
	return c.Do(ctx, Request{Method: http.MethodPut, Path: cscBase + url.PathEscape(id) + "/settings", Body: body, Project: project}, nil)
}

// SetCrowdSecHub replaces the hub rules.
func (c *Client) SetCrowdSecHub(ctx context.Context, project, id string, body map[string]any) error {
	return c.Do(ctx, Request{Method: http.MethodPut, Path: cscBase + url.PathEscape(id) + "/hub", Body: body, Project: project}, nil)
}

// SetCrowdSecSwitches changes the switches applied without a node roll.
func (c *Client) SetCrowdSecSwitches(ctx context.Context, project, id string, body map[string]any) error {
	return c.Do(ctx, Request{Method: http.MethodPatch, Path: cscBase + url.PathEscape(id), Body: body, Project: project}, nil)
}

// UpgradeCrowdSecCluster upgrades the engine.
func (c *Client) UpgradeCrowdSecCluster(ctx context.Context, project, id, version string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: cscBase + url.PathEscape(id) + "/upgrade",
		Body: map[string]string{"version": version}, Project: project}, nil)
}

// ---------------------------------------------------------------- load balancers

// BalancerNode is a node of a load balancer.
type BalancerNode struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	State     string   `json:"state"`
	Online    bool     `json:"online"`
	PublicIPs []string `json:"public_ips"`
	IPStatus  string   `json:"ip_status"`
	Role      string   `json:"role"`
	CreatedAt string   `json:"created_at"`
}

// BalancerPool is a load balancer: a pool of nodes with public addresses.
type BalancerPool struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Engine       string         `json:"engine"`
	HTTPMode     string         `json:"http_mode"`
	DNSFailover  string         `json:"dns_failover"`
	Status       string         `json:"status"`
	Problem      string         `json:"problem"`
	Nodes        []BalancerNode `json:"nodes"`
	PublicIPs    []string       `json:"public_ips"`
	ManagedBy    string         `json:"managed_by"`
	Tariff       *IDName        `json:"tariff"`
	Location     *Location      `json:"location"`
	IPCountry    string         `json:"ip_country"`
	EngineChange *struct {
		To    string `json:"to"`
		Stage string `json:"stage"`
	} `json:"engine_change"`
	EngineFailure *struct {
		Reason string `json:"reason"`
	} `json:"engine_failure"`
}

// ServingNodes are the pool's nodes outside an engine change.
func (p BalancerPool) ServingNodes() []BalancerNode {
	out := make([]BalancerNode, 0, len(p.Nodes))
	for _, n := range p.Nodes {
		if n.Role == "" {
			out = append(out, n)
		}
	}
	return out
}

// GetBalancer reads a load balancer.
func (c *Client) GetBalancer(ctx context.Context, project, id string) (BalancerPool, error) {
	var out BalancerPool
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/cloud/balancers/pools/" + url.PathEscape(id), Project: project}, &out)
	return out, err
}

// OrderBalancer orders a load balancer.
func (c *Client) OrderBalancer(ctx context.Context, project string, body map[string]any) (BalancerPool, error) {
	raw, err := c.OrderManaged(ctx, project, "balancers", body)
	if err != nil {
		return BalancerPool{}, err
	}
	var out struct {
		Pool BalancerPool `json:"pool"`
	}
	err = json.Unmarshal(raw, &out)
	return out.Pool, err
}

// UpdateBalancer changes a load balancer's name, HTTP mode and DNS failover.
func (c *Client) UpdateBalancer(ctx context.Context, project, id string, body map[string]any) error {
	return c.Do(ctx, Request{Method: http.MethodPut, Path: "/cloud/balancers/pools/" + url.PathEscape(id), Body: body, Project: project}, nil)
}

// AddBalancerNodes adds nodes.
func (c *Client) AddBalancerNodes(ctx context.Context, project, id string, count int) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/balancers/pools/" + url.PathEscape(id) + "/nodes",
		Body: map[string]int{"count": count}, Project: project}, nil)
}

// RemoveBalancerNode removes a node with its machine and address.
func (c *Client) RemoveBalancerNode(ctx context.Context, project, id, node string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/balancers/pools/" + url.PathEscape(id) + "/nodes/" + url.PathEscape(node),
		Project: project}, nil)
}

// ChangeBalancerEngine starts moving a load balancer to another engine.
func (c *Client) ChangeBalancerEngine(ctx context.Context, project, id, engine string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/balancers/pools/" + url.PathEscape(id) + "/engine",
		Body: map[string]string{"engine": engine}, Project: project}, nil)
}

// DeleteBalancer deletes a load balancer with its routes and upstreams.
func (c *Client) DeleteBalancer(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/balancers/pools/" + url.PathEscape(id), Project: project}, nil)
}

// UpstreamTarget is a backend of an upstream.
type UpstreamTarget struct {
	Address       string `json:"address,omitempty"`
	Ref           string `json:"ref,omitempty"`
	Port          int    `json:"port"`
	Weight        int    `json:"weight,omitempty"`
	Role          string `json:"role,omitempty"`
	AddressSource string `json:"address_source,omitempty"`
}

// UpstreamHealth is the active health check of an upstream.
type UpstreamHealth struct {
	Enabled  bool   `json:"enabled"`
	Path     string `json:"path,omitempty"`
	Interval string `json:"interval,omitempty"`
	Timeout  string `json:"timeout,omitempty"`
	Rises    int    `json:"rises,omitempty"`
	Falls    int    `json:"falls,omitempty"`
}

// Upstream is a set of backends routes send traffic to.
type Upstream struct {
	ID        string           `json:"id,omitempty"`
	Name      string           `json:"name"`
	PoolID    string           `json:"pool_id,omitempty"`
	Enabled   bool             `json:"enabled"`
	Scheme    string           `json:"scheme"`
	Algorithm string           `json:"algorithm"`
	Health    *UpstreamHealth  `json:"health,omitempty"`
	Targets   []UpstreamTarget `json:"targets"`
}

const ingBase = "/cloud/proxy/ingresses/"

// GetUpstream reads an upstream.
func (c *Client) GetUpstream(ctx context.Context, project, id string) (Upstream, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: ingBase + "upstreams/" + url.PathEscape(id), Project: project})
	if err != nil {
		return Upstream{}, err
	}
	return DecodeObject[Upstream](raw, "upstream")
}

// SaveUpstream creates (id "") or replaces an upstream.
func (c *Client) SaveUpstream(ctx context.Context, project, id string, in Upstream) (Upstream, error) {
	method, p := http.MethodPost, ingBase+"upstreams"
	if id != "" {
		method, p = http.MethodPut, ingBase+"upstreams/"+url.PathEscape(id)
	}
	in.ID = ""
	raw, err := c.DoRaw(ctx, Request{Method: method, Path: p, Body: in, Project: project})
	if err != nil {
		return Upstream{}, err
	}
	return DecodeObject[Upstream](raw, "upstream")
}

// DeleteUpstream deletes an upstream.
func (c *Client) DeleteUpstream(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: ingBase + "upstreams/" + url.PathEscape(id), Project: project}, nil)
}

// RouteTLS is the TLS of an HTTP route.
type RouteTLS struct {
	Enabled       bool   `json:"enabled"`
	Managed       bool   `json:"managed"`
	RedirectHTTP  bool   `json:"redirect_http"`
	CertificateID string `json:"certificate_id,omitempty"`
}

// RouteDNS publishes an HTTP route's hosts in the project's DNS zones.
type RouteDNS struct {
	Managed bool `json:"managed"`
	Proxied bool `json:"proxied"`
	TTL     int  `json:"ttl,omitempty"`
}

// RouteAccess limits who reaches a route.
type RouteAccess struct {
	Allow      []string `json:"allow,omitempty"`
	Deny       []string `json:"deny,omitempty"`
	AllowLists []string `json:"allow_lists,omitempty"`
	DenyLists  []string `json:"deny_lists,omitempty"`
}

// RouteOptions are the options of a route this provider manages.
type RouteOptions struct {
	Access *RouteAccess `json:"access,omitempty"`
}

// Route sends a load balancer's traffic for some hosts (HTTP) or a port
// (stream) to an upstream.
type Route struct {
	ID            string        `json:"id,omitempty"`
	Name          string        `json:"name"`
	Description   string        `json:"description,omitempty"`
	PoolID        string        `json:"pool_id"`
	UpstreamID    string        `json:"upstream_id"`
	Enabled       bool          `json:"enabled"`
	Priority      int           `json:"priority,omitempty"`
	Layer         string        `json:"layer"`
	Hosts         []string      `json:"hosts"`
	TLS           *RouteTLS     `json:"tls,omitempty"`
	DNS           *RouteDNS     `json:"dns,omitempty"`
	ListenPort    int           `json:"listen_port,omitempty"`
	Protocol      string        `json:"protocol,omitempty"`
	ProxyProtocol bool          `json:"proxy_protocol,omitempty"`
	Options       *RouteOptions `json:"options,omitempty"`
	PublishError  string        `json:"publish_error,omitempty"`
	DNSError      string        `json:"dns_error,omitempty"`
}

// GetRoute reads a route.
func (c *Client) GetRoute(ctx context.Context, project, id string) (Route, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: ingBase + "routes/" + url.PathEscape(id), Project: project})
	if err != nil {
		return Route{}, err
	}
	return DecodeObject[Route](raw, "route")
}

// SaveRoute creates (id "") or replaces a route.
func (c *Client) SaveRoute(ctx context.Context, project, id string, in Route) (Route, error) {
	method, p := http.MethodPost, ingBase+"routes"
	if id != "" {
		method, p = http.MethodPut, ingBase+"routes/"+url.PathEscape(id)
	}
	in.ID, in.PublishError, in.DNSError = "", "", ""
	raw, err := c.DoRaw(ctx, Request{Method: method, Path: p, Body: in, Project: project})
	if err != nil {
		return Route{}, err
	}
	return DecodeObject[Route](raw, "route")
}

// DeleteRoute deletes a route (its DNS records are released).
func (c *Client) DeleteRoute(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: ingBase + "routes/" + url.PathEscape(id), Project: project}, nil)
}

// ---------------------------------------------------------------- VPN

// VPNHub is a machine of a VPN server.
type VPNHub struct {
	ID       FlexString `json:"id"`
	Primary  bool       `json:"primary"`
	Status   string     `json:"status"`
	PublicIP string     `json:"public_ip"`
}

// VPNServer is a managed VPN server (a group of hubs).
type VPNServer struct {
	ID         FlexString `json:"id"`
	Name       string     `json:"name"`
	Protocol   string     `json:"protocol"`
	Status     string     `json:"status"`
	Reason     string     `json:"reason"`
	Endpoint   string     `json:"endpoint"`
	PublicIP   string     `json:"public_ip"`
	Port       int        `json:"port"`
	Transport  string     `json:"transport"`
	PoolCIDR   string     `json:"pool_cidr"`
	DNSServers []string   `json:"dns_servers"`
	NetworkID  string     `json:"network_id"`
	Hubs       []VPNHub   `json:"hubs"`
	Tariff     *IDName    `json:"tariff"`
	Location   *Location  `json:"location"`
}

// GetVPNServer reads a VPN server.
func (c *Client) GetVPNServer(ctx context.Context, project, id string) (VPNServer, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/vpn/servers/" + url.PathEscape(id), Project: project})
	if err != nil {
		return VPNServer{}, err
	}
	return DecodeObject[VPNServer](raw, "server")
}

// OrderVPNServer orders a VPN server.
func (c *Client) OrderVPNServer(ctx context.Context, project string, body map[string]any) (VPNServer, error) {
	raw, err := c.OrderManaged(ctx, project, "vpn", body)
	if err != nil {
		return VPNServer{}, err
	}
	return DecodeObject[VPNServer](raw, "server")
}

// SetVPNDNS changes the DNS servers clients get.
func (c *Client) SetVPNDNS(ctx context.Context, project, id string, dns []string) error {
	if dns == nil {
		dns = []string{}
	}
	return c.Do(ctx, Request{Method: http.MethodPatch, Path: "/cloud/vpn/servers/" + url.PathEscape(id),
		Body: map[string]any{"dns_servers": dns}, Project: project}, nil)
}

// AddVPNHubs adds hubs (1–4 per call).
func (c *Client) AddVPNHubs(ctx context.Context, project, id string, count int) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/vpn/servers/" + url.PathEscape(id) + "/hubs",
		Body: map[string]int{"count": count}, Project: project}, nil)
}

// RemoveVPNHub removes a (non-primary) hub.
func (c *Client) RemoveVPNHub(ctx context.Context, project, id, hub string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/vpn/servers/" + url.PathEscape(id) + "/hubs/" + url.PathEscape(hub),
		Project: project}, nil)
}

// DeleteVPNServer deletes a VPN server and revokes its clients.
func (c *Client) DeleteVPNServer(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/vpn/servers/" + url.PathEscape(id), Project: project}, nil)
}

// VPNClient is a device of a VPN server.
type VPNClient struct {
	ID       FlexString `json:"id"`
	Name     string     `json:"name"`
	ServerID FlexString `json:"server_id"`
	Address  string     `json:"address"`
	Status   string     `json:"status"`
}

// VPNClientConfig is a new device with its configuration (shown once).
type VPNClientConfig struct {
	Client   VPNClient `json:"client"`
	Config   string    `json:"config"`
	Filename string    `json:"filename"`
}

// CreateVPNClient adds a device; its configuration is in the answer only.
func (c *Client) CreateVPNClient(ctx context.Context, project, server, name string) (VPNClientConfig, error) {
	var out VPNClientConfig
	err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/vpn/servers/" + url.PathEscape(server) + "/clients",
		Body: map[string]string{"name": name}, Project: project}, &out)
	return out, err
}

// ListVPNClients lists the devices of a server.
func (c *Client) ListVPNClients(ctx context.Context, project, server string) ([]VPNClient, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/vpn/servers/" + url.PathEscape(server) + "/clients", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[VPNClient](raw, "clients")
}

// RenameVPNClient renames a device.
func (c *Client) RenameVPNClient(ctx context.Context, project, server, id, name string) error {
	return c.Do(ctx, Request{Method: http.MethodPatch, Path: "/cloud/vpn/servers/" + url.PathEscape(server) + "/clients/" + url.PathEscape(id),
		Body: map[string]string{"name": name}, Project: project}, nil)
}

// RevokeVPNClient revokes a device.
func (c *Client) RevokeVPNClient(ctx context.Context, project, server, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/vpn/servers/" + url.PathEscape(server) + "/clients/" + url.PathEscape(id),
		Project: project}, nil)
}

// ---------------------------------------------------------------- S3

// Storage is a shared object storage buckets are made on.
type Storage struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Endpoint  string    `json:"endpoint"`
	Region    string    `json:"region"`
	PathStyle bool      `json:"path_style"`
	Available bool      `json:"available"`
	Location  *Location `json:"location"`
}

// Bucket is an S3 bucket of the project.
type Bucket struct {
	StorageID   string  `json:"storage_id"`
	Name        string  `json:"name"`
	ACL         string  `json:"acl"`
	Public      bool    `json:"public"`
	ObjectCount FlexInt `json:"object_count"`
	SizeBytes   FlexInt `json:"size_bytes"`
	Notice      string  `json:"notice"`
}

// StorageView lists the storages and the project's buckets.
type StorageView struct {
	Storages []Storage `json:"storages"`
	Buckets  []Bucket  `json:"buckets"`
}

// GetStorage lists the storages and the project's buckets.
func (c *Client) GetStorage(ctx context.Context, project string) (StorageView, error) {
	var out StorageView
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/cloud/storage", Project: project}, &out)
	return out, err
}

func bucketPath(storage, name string) string {
	return "/cloud/storage/buckets/" + url.PathEscape(storage) + "/" + url.PathEscape(name)
}

// CreateBucket creates a bucket.
func (c *Client) CreateBucket(ctx context.Context, project, storage, name, acl string) (Bucket, error) {
	var out Bucket
	err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/storage/buckets",
		Body: map[string]string{"storage_id": storage, "name": name, "acl": acl}, Project: project}, &out)
	return out, err
}

// GetBucket reads a bucket.
func (c *Client) GetBucket(ctx context.Context, project, storage, name string) (Bucket, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: bucketPath(storage, name), Project: project})
	if err != nil {
		return Bucket{}, err
	}
	return DecodeObject[Bucket](raw, "bucket")
}

// SetBucketACL makes a bucket private or public-read.
func (c *Client) SetBucketACL(ctx context.Context, project, storage, name, acl string) error {
	return c.Do(ctx, Request{Method: http.MethodPut, Path: bucketPath(storage, name) + "/acl",
		Body: map[string]string{"canned_acl": acl}, Project: project}, nil)
}

// EmptyBucket deletes up to a few hundred objects; remaining reports more.
func (c *Client) EmptyBucket(ctx context.Context, project, storage, name string) (bool, error) {
	var out struct {
		Remaining bool `json:"remaining"`
	}
	err := c.Do(ctx, Request{Method: http.MethodPost, Path: bucketPath(storage, name) + "/empty",
		Body: map[string]string{"prefix": ""}, Project: project}, &out)
	return out.Remaining, err
}

// DeleteBucket deletes an empty bucket.
func (c *Client) DeleteBucket(ctx context.Context, project, storage, name string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: bucketPath(storage, name), Project: project}, nil)
}

// BucketKey is an access key of a bucket.
type BucketKey struct {
	Permission      string `json:"permission"`
	State           string `json:"state"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

// IssueBucketKey issues the key of a permission level (it replaces the
// level's active key); the secret is in the answer only.
func (c *Client) IssueBucketKey(ctx context.Context, project, storage, name, permission string) (BucketKey, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: bucketPath(storage, name) + "/keys",
		Body: map[string]string{"permission": permission}, Project: project})
	if err != nil {
		return BucketKey{}, err
	}
	return DecodeObject[BucketKey](raw, "access_key")
}

// ListBucketKeys lists the three key levels of a bucket.
func (c *Client) ListBucketKeys(ctx context.Context, project, storage, name string) ([]BucketKey, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: bucketPath(storage, name) + "/keys", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[BucketKey](raw, "keys")
}

// RevokeBucketKey revokes the key of a permission level.
func (c *Client) RevokeBucketKey(ctx context.Context, project, storage, name, permission string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: bucketPath(storage, name) + "/keys/" + url.PathEscape(permission),
		Project: project}, nil)
}
