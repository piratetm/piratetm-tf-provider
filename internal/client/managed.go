package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// Managed services are ordered by a tariff (POST /cloud/managed/{service})
// and read, changed and deleted through the resource proxy. Every change
// is an operation of the platform: the detail answer carries the running
// operation, else the latest one.

// ManagedOperation is an operation of a managed service.
type ManagedOperation struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

// Terminal reports a finished operation.
func (o *ManagedOperation) Terminal() bool {
	if o == nil {
		return true
	}
	switch o.Status {
	case "succeeded", "failed", "cancelled", "done":
		return true
	}
	return false
}

// IDName is a reference with its display name.
type IDName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// OrderManaged orders a managed service and returns the raw answer.
func (c *Client) OrderManaged(ctx context.Context, project, service string, body any) ([]byte, error) {
	return c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/managed/" + url.PathEscape(service), Body: body, Project: project})
}

// ManagedCPUShare is the guaranteed CPU share of a managed service's nodes.
type ManagedCPUShare struct {
	CPUShare    int    `json:"cpu_share"`
	CPUShareMin int    `json:"cpu_share_min"`
	AvailableAt string `json:"available_at"`
}

func cpuSharePath(service, id, pool string) (string, url.Values) {
	q := url.Values{}
	if pool != "" {
		q.Set("pool", pool)
	}
	return "/cloud/managed/" + url.PathEscape(service) + "/" + url.PathEscape(id) + "/cpu-share", q
}

// GetManagedCPUShare reads the CPU share of a managed service (pool — a
// Kubernetes pool).
func (c *Client) GetManagedCPUShare(ctx context.Context, project, service, id, pool string) (ManagedCPUShare, error) {
	p, q := cpuSharePath(service, id, pool)
	var out ManagedCPUShare
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: p, Query: q, Project: project}, &out)
	return out, err
}

// SetManagedCPUShare changes the CPU share of a managed service's nodes (at
// most once an hour; nodes keep running).
func (c *Client) SetManagedCPUShare(ctx context.Context, project, service, id, pool string, share int) error {
	p, _ := cpuSharePath(service, id, "")
	body := map[string]any{"cpu_share": share}
	if pool != "" {
		body["pool"] = pool
	}
	return c.Do(ctx, Request{Method: http.MethodPost, Path: p, Body: body, Project: project}, nil)
}

// ---------------------------------------------------------------- databases

// DBEndpoint is an address clients connect to.
type DBEndpoint struct {
	Kind   string   `json:"kind"`
	Hosts  []string `json:"hosts"`
	Port   int      `json:"port"`
	Pooled bool     `json:"pooled"`
	URI    string   `json:"uri"`
}

// DBCluster is a managed database cluster.
type DBCluster struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	FullName      string       `json:"full_name"`
	Engine        string       `json:"engine"`
	Version       string       `json:"version"`
	Status        string       `json:"status"`
	StatusMessage string       `json:"status_message"`
	ErrorCode     string       `json:"error_code"`
	DesiredNodes  int          `json:"desired_nodes"`
	LeaderNodeID  string       `json:"leader_node_id"`
	Endpoints     []DBEndpoint `json:"endpoints"`
	CACert        string       `json:"ca_cert"`
	Tariff        *IDName      `json:"tariff"`
	Location      *Location    `json:"location"`
	Health        struct {
		Leader string `json:"leader"`
	} `json:"health"`
}

// DBNode is a node of a database cluster.
type DBNode struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Engine struct {
		Role string `json:"role"`
	} `json:"engine"`
}

// DBDetail is a database cluster with its nodes and operation.
type DBDetail struct {
	Cluster   DBCluster         `json:"cluster"`
	Nodes     []DBNode          `json:"nodes"`
	Operation *ManagedOperation `json:"operation"`
}

// Primary reports whether a node is the cluster's primary.
func (d DBDetail) Primary(n DBNode) bool {
	switch n.Engine.Role {
	case "primary", "master", "leader":
		return true
	}
	return n.ID == d.Cluster.LeaderNodeID || n.Name != "" && n.Name == d.Cluster.Health.Leader
}

const dbcBase = "/cloud/proxy/database-clusters/clusters/"

// GetDBCluster reads a database cluster.
func (c *Client) GetDBCluster(ctx context.Context, project, id string) (DBDetail, error) {
	var out DBDetail
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: dbcBase + url.PathEscape(id), Project: project}, &out)
	return out, err
}

// DeleteDBCluster deletes a database cluster with its machines and data.
func (c *Client) DeleteDBCluster(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: dbcBase + url.PathEscape(id), Project: project}, nil)
}

// AddDBNodes adds nodes to a database cluster.
func (c *Client) AddDBNodes(ctx context.Context, project, id string, count int) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/databases/clusters/" + url.PathEscape(id) + "/nodes",
		Body: map[string]int{"count": count}, Project: project}, nil)
}

// RemoveDBNode removes a (non-primary) node of a database cluster.
func (c *Client) RemoveDBNode(ctx context.Context, project, id, node string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/databases/clusters/" + url.PathEscape(id) + "/nodes/" + url.PathEscape(node),
		Project: project}, nil)
}

// ChangeDBTariff moves a database cluster to another tariff (nodes are resized one by one).
func (c *Client) ChangeDBTariff(ctx context.Context, project, id, tariff string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/databases/clusters/" + url.PathEscape(id) + "/tariff",
		Body: map[string]string{"tariff_id": tariff}, Project: project}, nil)
}

// UpgradeDBCluster upgrades a database cluster to a minor version of its release.
func (c *Client) UpgradeDBCluster(ctx context.Context, project, id, version string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: dbcBase + url.PathEscape(id) + "/upgrade",
		Body: map[string]string{"version": version}, Project: project}, nil)
}

// SetDBParameters changes engine settings ("" resets one to the default).
func (c *Client) SetDBParameters(ctx context.Context, project, id string, params map[string]string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: dbcBase + url.PathEscape(id) + "/parameters",
		Body: map[string]any{"parameters": params, "restart_if_needed": true}, Project: project}, nil)
}

// DBCredentials are the accounts of a database cluster (sensitive).
type DBCredentials struct {
	Superuser *Credential `json:"superuser"`
	Owner     *Credential `json:"owner"`
	Root      *Credential `json:"root"`
	Database  string      `json:"database"`
	CACert    string      `json:"ca_cert"`
}

// Credential is a user name and its password.
type Credential struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// GetDBCredentials reads the accounts of a database cluster (every read is
// written to the cluster's journal).
func (c *Client) GetDBCredentials(ctx context.Context, project, id string) (DBCredentials, error) {
	var out DBCredentials
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: dbcBase + url.PathEscape(id) + "/credentials", Project: project}, &out)
	return out, err
}

// ---------------------------------------------------------------- Kubernetes

// K8sPool is a pool of a Kubernetes cluster (the control plane is "cp").
type K8sPool struct {
	Name   string            `json:"name"`
	Role   string            `json:"role"`
	Count  int               `json:"count"`
	Labels map[string]string `json:"labels"`
	Taints []string          `json:"taints"`
	Tariff *IDName           `json:"tariff"`
}

// K8sAPI is how the Kubernetes API is published.
type K8sAPI struct {
	Mode     string     `json:"mode"`
	Hostname string     `json:"hostname"`
	Status   string     `json:"status"`
	Message  string     `json:"message"`
	ZoneID   FlexString `json:"zone_id"`
}

// K8sCluster is a managed Kubernetes cluster.
type K8sCluster struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	FullName      string    `json:"full_name"`
	Version       string    `json:"version"`
	Status        string    `json:"status"`
	StatusMessage string    `json:"status_message"`
	ErrorCode     string    `json:"error_code"`
	Initialized   bool      `json:"initialized"`
	APIURL        string    `json:"api_url"`
	CACert        string    `json:"ca_cert"`
	NetworkID     string    `json:"network_id"`
	Tariff        *IDName   `json:"tariff"`
	Location      *Location `json:"location"`
	API           *K8sAPI   `json:"api"`
	Spec          struct {
		Pools []K8sPool `json:"pools"`
	} `json:"spec"`
}

// Pool finds a pool by name.
func (k K8sCluster) Pool(name string) (K8sPool, bool) {
	for _, p := range k.Spec.Pools {
		if p.Name == name {
			return p, true
		}
	}
	return K8sPool{}, false
}

// K8sDetail is a Kubernetes cluster with its operation.
type K8sDetail struct {
	Cluster   K8sCluster        `json:"cluster"`
	Operation *ManagedOperation `json:"operation"`
}

const k8sBase = "/cloud/proxy/kubernetes-clusters/clusters/"

// GetK8sCluster reads a Kubernetes cluster.
func (c *Client) GetK8sCluster(ctx context.Context, project, id string) (K8sDetail, error) {
	var out K8sDetail
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: k8sBase + url.PathEscape(id), Project: project}, &out)
	return out, err
}

// DeleteK8sCluster deletes a Kubernetes cluster with its nodes and API load balancer.
func (c *Client) DeleteK8sCluster(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/kubernetes/clusters/" + url.PathEscape(id), Project: project}, nil)
}

// K8sPoolInput is a new worker pool.
type K8sPoolInput struct {
	Name     string            `json:"name"`
	TariffID string            `json:"tariff_id"`
	Count    int               `json:"count"`
	Labels   map[string]string `json:"labels,omitempty"`
	Taints   []string          `json:"taints,omitempty"`
	CPUShare int               `json:"cpu_share,omitempty"`
}

// ScaleK8sPool sets the node count of a pool ("cp" — the control plane: 1, 3 or 5).
func (c *Client) ScaleK8sPool(ctx context.Context, project, id, pool string, count int) error {
	return c.Do(ctx, Request{Method: http.MethodPost,
		Path: "/cloud/kubernetes/clusters/" + url.PathEscape(id) + "/pools/" + url.PathEscape(pool) + "/scale",
		Body: map[string]int{"count": count}, Project: project}, nil)
}

// AddK8sPool adds a worker pool.
func (c *Client) AddK8sPool(ctx context.Context, project, id string, in K8sPoolInput) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/kubernetes/clusters/" + url.PathEscape(id) + "/pools",
		Body: in, Project: project}, nil)
}

// RemoveK8sPool removes a worker pool (its name stays taken).
func (c *Client) RemoveK8sPool(ctx context.Context, project, id, pool string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete,
		Path: "/cloud/kubernetes/clusters/" + url.PathEscape(id) + "/pools/" + url.PathEscape(pool), Project: project}, nil)
}

// UpgradeK8sCluster upgrades Kubernetes (workers are drained one by one).
func (c *Client) UpgradeK8sCluster(ctx context.Context, project, id, version string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: k8sBase + url.PathEscape(id) + "/upgrade",
		Body: map[string]string{"version": version}, Project: project}, nil)
}

// Kubeconfig is the cluster administrator's kubeconfig (sensitive).
type Kubeconfig struct {
	APIURL     string `json:"api_url"`
	Kubeconfig string `json:"kubeconfig"`
}

// GetKubeconfig reads the administrator's kubeconfig (every read is
// written to the cluster's journal).
func (c *Client) GetKubeconfig(ctx context.Context, project, id string) (Kubeconfig, error) {
	var out Kubeconfig
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: k8sBase + url.PathEscape(id) + "/kubeconfig", Project: project}, &out)
	return out, err
}

// ---------------------------------------------------------------- NFS

// NFSServer is a managed NFS server.
type NFSServer struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Version       string    `json:"version"`
	Status        string    `json:"status"`
	StatusMessage string    `json:"status_message"`
	MountAddress  string    `json:"mount_address"`
	Tariff        *IDName   `json:"tariff"`
	Location      *Location `json:"location"`
	Network       *struct {
		ID string `json:"id"`
	} `json:"network"`
	Storage *struct {
		IncludedGB int `json:"included_gb"`
		DiskGB     int `json:"disk_gb"`
	} `json:"storage"`
	Spec struct {
		Domain string `json:"domain"`
	} `json:"spec"`
}

// NFSShare is an export of an NFS server.
type NFSShare struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Path         string   `json:"path"`
	Pseudo       string   `json:"pseudo"`
	NFSVersion   string   `json:"nfs_version"`
	Squash       string   `json:"squash"`
	AccessMode   string   `json:"access_mode"`
	AllowedCIDRs []string `json:"allowed_cidrs"`
	QuotaBytes   FlexInt  `json:"quota_bytes"`
	Status       string   `json:"status"`
}

// NFSDetail is an NFS server with its shares and operation.
type NFSDetail struct {
	Server    NFSServer         `json:"server"`
	Shares    []NFSShare        `json:"shares"`
	Operation *ManagedOperation `json:"operation"`
}

const nfsBase = "/cloud/proxy/nfs/servers/"

// GetNFSServer reads an NFS server.
func (c *Client) GetNFSServer(ctx context.Context, project, id string) (NFSDetail, error) {
	var out NFSDetail
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: nfsBase + url.PathEscape(id), Project: project}, &out)
	return out, err
}

// DeleteNFSServer deletes an NFS server with its data.
func (c *Client) DeleteNFSServer(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: nfsBase + url.PathEscape(id), Project: project}, nil)
}

// GrowNFSDisk makes the disk of an NFS server bigger (it restarts).
func (c *Client) GrowNFSDisk(ctx context.Context, project, id string, gb int) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/nfs/servers/" + url.PathEscape(id) + "/storage",
		Body: map[string]int{"disk_gb": gb}, Project: project}, nil)
}

// ChangeNFSTariff moves an NFS server to another tariff.
func (c *Client) ChangeNFSTariff(ctx context.Context, project, id, tariff string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/nfs/servers/" + url.PathEscape(id) + "/tariff",
		Body: map[string]string{"tariff_id": tariff}, Project: project}, nil)
}

// UpgradeNFSServer upgrades the NFS engine within its major version.
func (c *Client) UpgradeNFSServer(ctx context.Context, project, id, version string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: nfsBase + url.PathEscape(id) + "/upgrade",
		Body: map[string]string{"version": version}, Project: project}, nil)
}

// NFSShareInput creates or changes a share.
type NFSShareInput struct {
	Name         string   `json:"name,omitempty"`
	NFSVersion   string   `json:"nfs_version"`
	Squash       string   `json:"squash"`
	AccessMode   string   `json:"access_mode"`
	AllowedCIDRs []string `json:"allowed_cidrs"`
	QuotaBytes   int64    `json:"quota_bytes"`
}

// GetNFSShare reads a share.
func (c *Client) GetNFSShare(ctx context.Context, project, server, share string) (NFSShare, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: nfsBase + url.PathEscape(server) + "/shares/" + url.PathEscape(share),
		Project: project})
	if err != nil {
		return NFSShare{}, err
	}
	return DecodeObject[NFSShare](raw, "share")
}

// CreateNFSShare creates a share.
func (c *Client) CreateNFSShare(ctx context.Context, project, server string, in NFSShareInput) (NFSShare, *ManagedOperation, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: nfsBase + url.PathEscape(server) + "/shares", Body: in, Project: project})
	if err != nil {
		return NFSShare{}, nil, err
	}
	var out struct {
		Share     NFSShare          `json:"share"`
		Operation *ManagedOperation `json:"operation"`
	}
	err = json.Unmarshal(raw, &out)
	return out.Share, out.Operation, err
}

// UpdateNFSShare changes a share.
func (c *Client) UpdateNFSShare(ctx context.Context, project, server, share string, in NFSShareInput) error {
	in.Name = ""
	return c.Do(ctx, Request{Method: http.MethodPatch, Path: nfsBase + url.PathEscape(server) + "/shares/" + url.PathEscape(share),
		Body: in, Project: project}, nil)
}

// DeleteNFSShare removes a share (keepData leaves its files on the server).
func (c *Client) DeleteNFSShare(ctx context.Context, project, server, share string, keepData bool) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: nfsBase + url.PathEscape(server) + "/shares/" + url.PathEscape(share),
		Query: url.Values{"keep_data": {strconv.FormatBool(keepData)}}, Project: project}, nil)
}

// NFSMount is how clients mount a share.
type NFSMount struct {
	Address string `json:"address"`
	Export  string `json:"export"`
	Command string `json:"command"`
	Fstab   string `json:"fstab"`
}

// GetNFSMount reads how clients mount a share.
func (c *Client) GetNFSMount(ctx context.Context, project, server, share string) (NFSMount, error) {
	var out NFSMount
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: nfsBase + url.PathEscape(server) + "/shares/" + url.PathEscape(share) + "/mount",
		Project: project}, &out)
	return out, err
}

// ---------------------------------------------------------------- Vault

// VaultCluster is a managed Vault (OpenBao) cluster.
type VaultCluster struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Version        string `json:"version"`
	Status         string `json:"status"`
	StatusMessage  string `json:"status_message"`
	DesiredNodes   int    `json:"desired_nodes"`
	APIAddress     string `json:"api_address"`
	CACert         string `json:"ca_cert"`
	VaultAccountID FlexString
	PendingReveal  bool `json:"pending_reveal"`
}

// UnmarshalJSON keeps vault_account_id whatever its JSON type.
func (v *VaultCluster) UnmarshalJSON(b []byte) error {
	type plain VaultCluster
	var aux struct {
		plain
		VaultAccountID FlexString `json:"vault_account_id"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	*v = VaultCluster(aux.plain)
	v.VaultAccountID = aux.VaultAccountID
	return nil
}

// VaultDetail is a Vault cluster with its operation.
type VaultDetail struct {
	Cluster   VaultCluster      `json:"cluster"`
	Operation *ManagedOperation `json:"operation"`
}

const vaultBase = "/cloud/proxy/vault-clusters/clusters/"

// GetVaultCluster reads a Vault cluster.
func (c *Client) GetVaultCluster(ctx context.Context, project, id string) (VaultDetail, error) {
	var out VaultDetail
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: vaultBase + url.PathEscape(id), Project: project}, &out)
	return out, err
}

// DeleteVaultCluster deletes a Vault cluster with its data.
func (c *Client) DeleteVaultCluster(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: vaultBase + url.PathEscape(id), Project: project}, nil)
}

// UpgradeVaultCluster upgrades OpenBao.
func (c *Client) UpgradeVaultCluster(ctx context.Context, project, id, version string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: vaultBase + url.PathEscape(id) + "/upgrade",
		Body: map[string]string{"version": version}, Project: project}, nil)
}

// VaultReveal is the initial root token of a Vault cluster, shown for a day
// after it is made (sensitive).
type VaultReveal struct {
	RootToken string `json:"root_token"`
}

// GetVaultReveal reads the initial root token while it is still shown.
func (c *Client) GetVaultReveal(ctx context.Context, project, id string) (VaultReveal, error) {
	var out VaultReveal
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: vaultBase + url.PathEscape(id) + "/reveal", Project: project}, &out)
	return out, err
}
