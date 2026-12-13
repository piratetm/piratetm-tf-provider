package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// VPS statuses (the infrastructure layer's words).
const (
	VPSCreating     = "creating"
	VPSActive       = "active"
	VPSRunning      = "running"
	VPSStopped      = "stopped"
	VPSError        = "error"
	VPSFailed       = "failed"
	VPSDeleting     = "deleting"
	VPSDeleted      = "deleted"
	VPSReinstalling = "reinstalling"
	VPSMigrating    = "migrating"
)

// VPSAddress is one address of a server.
type VPSAddress struct {
	IP      string `json:"ip"`
	Version string `json:"version"`
	Type    string `json:"type"`
	Iface   string `json:"iface"`
}

// VPSStatusInfo is the progress of a server's current step.
type VPSStatusInfo struct {
	Status          string `json:"status"`
	ProgressPercent int    `json:"progress_percent"`
	CurrentStep     string `json:"current_step"`
	Message         string `json:"message"`
	ErrorMessage    string `json:"error_message"`
	ErrorCode       string `json:"error_code"`
	LastError       string `json:"last_error"`
}

// VPS is a server of the project.
type VPS struct {
	ID          FlexString     `json:"id"`
	ServerID    string         `json:"server_id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Status      string         `json:"status"`
	IP          string         `json:"ip"`
	IPv6        string         `json:"ipv6"`
	PrivateIP   string         `json:"private_ip"`
	Networks    []VPSAddress   `json:"networks"`
	OS          string         `json:"os"`
	OSName      string         `json:"os_name"`
	CPU         int            `json:"cpu"`
	RAM         int            `json:"ram"`
	Storage     int            `json:"storage"`
	Region      string         `json:"region"`
	ProjectID   string         `json:"project_id"`
	Tags        []string       `json:"tags"`
	StatusInfo  *VPSStatusInfo `json:"status_info"`
	Locked      bool           `json:"locked"`
	LockNote    string         `json:"lock_note"`
	CreatedAt   string         `json:"created_at"`
	UpdatedAt   string         `json:"updated_at"`
}

// Failure is the reason a server is in error ("" — none known).
func (v VPS) Failure() string {
	if v.StatusInfo == nil {
		return ""
	}
	for _, s := range []string{v.StatusInfo.ErrorMessage, v.StatusInfo.LastError, v.StatusInfo.ErrorCode, v.StatusInfo.Message} {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// PublicIPv4 lists the public IPv4 addresses of the server.
func (v VPS) PublicIPv4() []string {
	seen := map[string]bool{}
	var out []string
	add := func(ip string) {
		parsed := net.ParseIP(strings.TrimSpace(ip))
		if parsed == nil || parsed.To4() == nil || parsed.IsPrivate() || parsed.IsLoopback() || parsed.IsLinkLocalUnicast() ||
			isSharedAddressSpace(parsed) {
			return
		}
		s := parsed.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	add(v.IP)
	for _, n := range v.Networks {
		add(n.IP)
	}
	return out
}

// PrivateIPv4 is the private IPv4 address of the server: an RFC 1918
// address first, else a shared (100.64.0.0/10) one.
func (v VPS) PrivateIPv4() string {
	candidates := []string{v.PrivateIP, v.IP}
	for _, n := range v.Networks {
		candidates = append(candidates, n.IP)
	}
	shared := ""
	for _, ip := range candidates {
		parsed := net.ParseIP(strings.TrimSpace(ip))
		if parsed == nil || parsed.To4() == nil {
			continue
		}
		if parsed.IsPrivate() {
			return parsed.String()
		}
		if shared == "" && isSharedAddressSpace(parsed) {
			shared = parsed.String()
		}
	}
	return shared
}

// isSharedAddressSpace is 100.64.0.0/10 (carrier-grade NAT).
func isSharedAddressSpace(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64
}

// DataDiskInput is an extra disk made with a new server.
type DataDiskInput struct {
	Media  string `json:"media"`
	SizeGB int    `json:"size_gb"`
	Tier   string `json:"tier,omitempty"`
}

// VPSOrderInput orders one server of a tariff in a location.
type VPSOrderInput struct {
	TariffID        string          `json:"tariff_id"`
	Location        string          `json:"location"`
	Image           string          `json:"image"`
	Name            string          `json:"name"`
	SSHKeyIDs       []int           `json:"ssh_key_ids,omitempty"`
	SSHProfileID    string          `json:"ssh_profile_id,omitempty"`
	UserData        string          `json:"user_data,omitempty"`
	Password        string          `json:"password,omitempty"`
	PublicIPCountry string          `json:"public_ip_country,omitempty"`
	PublicIPCount   int             `json:"public_ip_count,omitempty"`
	PublicIPWait    bool            `json:"public_ip_wait,omitempty"`
	NetworkID       string          `json:"network_id,omitempty"`
	ExtraNetworkIDs []string        `json:"extra_network_ids,omitempty"`
	DataDisks       []DataDiskInput `json:"data_disks,omitempty"`
	CPUShare        int             `json:"cpu_share,omitempty"`
	RootDiskTier    string          `json:"root_disk_tier,omitempty"`
}

// VPSAccess is the password of a server, shown once.
type VPSAccess struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Pending  bool   `json:"pending"`
}

// VPSOrderResult is what an order made: the server's numeric id (may be
// empty while the infrastructure layer is still placing it), its stable
// server_id and, for a Windows image, its Administrator password.
type VPSOrderResult struct {
	ID       string
	ServerID string
	Access   *VPSAccess
}

// OrderVPS orders a server.
func (c *Client) OrderVPS(ctx context.Context, project string, in VPSOrderInput) (VPSOrderResult, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/vps", Body: in, Project: project})
	if err != nil {
		return VPSOrderResult{}, err
	}
	return parseVPSOrder(raw)
}

func parseVPSOrder(raw []byte) (VPSOrderResult, error) {
	var top struct {
		Access  *VPSAccess        `json:"access"`
		Server  json.RawMessage   `json:"server"`
		Servers []json.RawMessage `json:"servers"`
		Failed  *struct {
			Name  string `json:"name"`
			Error string `json:"error"`
		} `json:"failed"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return VPSOrderResult{}, fmt.Errorf("cannot decode the order answer: %w", err)
	}
	item := raw
	switch {
	case len(top.Server) > 0 && string(top.Server) != "null":
		item = top.Server
	case len(top.Servers) > 0:
		item = top.Servers[0]
	case top.Failed != nil:
		return VPSOrderResult{}, fmt.Errorf("the server %s was not created: %s", top.Failed.Name, top.Failed.Error)
	}
	var ids struct {
		ID       FlexString `json:"id"`
		ServerID FlexString `json:"server_id"`
	}
	if err := json.Unmarshal(item, &ids); err != nil {
		return VPSOrderResult{}, fmt.Errorf("cannot decode the created server: %w", err)
	}
	out := VPSOrderResult{ID: ids.ID.String(), ServerID: ids.ServerID.String(), Access: top.Access}
	if out.ID == "" && out.ServerID == "" {
		return out, fmt.Errorf("the order answer names no server")
	}
	return out, nil
}

func vpsPath(id string, suffix string) string {
	return "/cloud/proxy/vps/servers/" + url.PathEscape(id) + suffix
}

// GetVPS reads a server of the project.
func (c *Client) GetVPS(ctx context.Context, project, id string) (VPS, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: vpsPath(id, ""), Project: project})
	if err != nil {
		return VPS{}, err
	}
	return DecodeObject[VPS](raw, "server", "vps")
}

// ListVPS lists the servers of the project.
func (c *Client) ListVPS(ctx context.Context, project string) ([]VPS, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/proxy/vps/servers", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[VPS](raw, "servers")
}

// RenameVPS gives a server another name.
func (c *Client) RenameVPS(ctx context.Context, project, id, name string) error {
	return c.Do(ctx, Request{Method: http.MethodPut, Path: vpsPath(id, "/name"), Body: map[string]any{"name": name}, Project: project}, nil)
}

// VPSPower starts, stops or restarts a server (action: start | stop | restart).
func (c *Client) VPSPower(ctx context.Context, project, id, action string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: vpsPath(id, "/"+action), Project: project}, nil)
}

// DeleteVPS deletes a server.
func (c *Client) DeleteVPS(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: vpsPath(id, ""), Project: project}, nil)
}

// ReinstallVPS puts another (or the same) image on a server; everything on
// its system disk is lost. A Windows image answers its new password once.
func (c *Client) ReinstallVPS(ctx context.Context, project, id, image, password string) (*VPSAccess, error) {
	body := map[string]string{"image": image}
	if password != "" {
		body["password"] = password
	}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/vps/" + url.PathEscape(id) + "/reinstall", Body: body, Project: project})
	if err != nil {
		return nil, err
	}
	var out struct {
		Access *VPSAccess `json:"access"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.Access, nil
}

// ReinstallState is the last reinstall of a server.
type ReinstallState struct {
	State      string `json:"state"`
	Error      string `json:"error"`
	ErrorCode  string `json:"error_code"`
	Image      string `json:"image"`
	FinishedAt string `json:"finished_at"`
}

// GetReinstall reads the last reinstall of a server.
func (c *Client) GetReinstall(ctx context.Context, project, id string) (ReinstallState, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: vpsPath(id, "/reinstall"), Project: project})
	if err != nil {
		return ReinstallState{}, err
	}
	return DecodeObject[ReinstallState](raw, "reinstall")
}

// SetVPSPassword sets a new password of the server's user ("" — generated);
// the answer carries it once.
func (c *Client) SetVPSPassword(ctx context.Context, project, id, password string) (*VPSAccess, error) {
	body := map[string]string{}
	if password != "" {
		body["password"] = password
	}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/vps/" + url.PathEscape(id) + "/password", Body: body, Project: project})
	if err != nil {
		return nil, err
	}
	access, err := DecodeObject[VPSAccess](raw, "access")
	if err != nil {
		return nil, err
	}
	return &access, nil
}

// ResizeState is the last change of a server's size or CPU share.
type ResizeState struct {
	State string `json:"state"`
	Error string `json:"error"`
}

// GetResize reads the last resize of a server.
func (c *Client) GetResize(ctx context.Context, project, id string) (ResizeState, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: vpsPath(id, "/resize"), Project: project})
	if err != nil {
		return ResizeState{}, err
	}
	return DecodeObject[ResizeState](raw, "resize")
}

// ChangeVPSTariff moves a server to another VPS tariff (it restarts).
func (c *Client) ChangeVPSTariff(ctx context.Context, project, id, tariffID string) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/vps/" + url.PathEscape(id) + "/tariff",
		Body: map[string]string{"tariff_id": tariffID}, Project: project}, nil)
}

// CPUShare is the guaranteed CPU share of a server.
type CPUShare struct {
	CPUShare    int    `json:"cpu_share"`
	CPUShareMin int    `json:"cpu_share_min"`
	AvailableAt string `json:"available_at"`
}

// GetCPUShare reads the guaranteed CPU share of a server.
func (c *Client) GetCPUShare(ctx context.Context, project, id string) (CPUShare, error) {
	var out CPUShare
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/cloud/vps/" + url.PathEscape(id) + "/cpu-share", Project: project}, &out)
	return out, err
}

// SetCPUShare changes the guaranteed CPU share of a server (it keeps running;
// the share changes at most once an hour).
func (c *Client) SetCPUShare(ctx context.Context, project, id string, share int) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: "/cloud/vps/" + url.PathEscape(id) + "/cpu-share",
		Body: map[string]int{"cpu_share": share}, Project: project}, nil)
}

// Disk is a disk of a server.
type Disk struct {
	Key    string `json:"key"`
	SizeGB int    `json:"size_gb"`
	Boot   bool   `json:"boot"`
	Media  string `json:"media"`
}

// ListDisks lists the disks of a server.
func (c *Client) ListDisks(ctx context.Context, project, id string) ([]Disk, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: vpsPath(id, "/disks"), Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[Disk](raw, "disks")
}

// AddDisk adds an extra disk to a server.
func (c *Client) AddDisk(ctx context.Context, project, id string, sizeGB int) (Disk, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/vps/" + url.PathEscape(id) + "/disks",
		Body: map[string]int{"size_gb": sizeGB}, Project: project})
	if err != nil {
		return Disk{}, err
	}
	return DecodeObject[Disk](raw, "disk")
}

// GrowDisk makes an extra disk bigger (disks never shrink).
func (c *Client) GrowDisk(ctx context.Context, project, id, key string, sizeGB int) (Disk, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost,
		Path: "/cloud/vps/" + url.PathEscape(id) + "/disks/" + url.PathEscape(key) + "/resize",
		Body: map[string]int{"size_gb": sizeGB}, Project: project})
	if err != nil {
		return Disk{}, err
	}
	return DecodeObject[Disk](raw, "disk")
}

// RemoveDisk removes an extra disk with its data.
func (c *Client) RemoveDisk(ctx context.Context, project, id, key string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/vps/" + url.PathEscape(id) + "/disks/" + url.PathEscape(key),
		Project: project}, nil)
}

// PublicIP is a public address of a server.
type PublicIP struct {
	Address string `json:"address"`
	Country string `json:"country"`
	// Status is planned | applied | error, or waiting (no address yet).
	Status string `json:"status"`
}

// AddPublicIP gives a server a public IPv4 address of the country.
func (c *Client) AddPublicIP(ctx context.Context, project, id, country string, wait bool) (PublicIP, error) {
	body := map[string]any{"country": strings.ToUpper(country)}
	if wait {
		body["wait"] = true
	}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/vps/" + url.PathEscape(id) + "/public-ips", Body: body, Project: project})
	if err != nil {
		return PublicIP{}, err
	}
	return DecodeObject[PublicIP](raw, "address", "public_ip")
}

// RemovePublicIP takes a public address back from a server.
func (c *Client) RemovePublicIP(ctx context.Context, project, id, address string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete,
		Path: "/cloud/vps/" + url.PathEscape(id) + "/public-ips/" + url.PathEscape(address), Project: project}, nil)
}

// AddressCountry is a public address of the project's machines.
type AddressCountry struct {
	Address string `json:"address"`
	Country string `json:"country"`
}

// ListAddresses lists the public addresses of the project's machines.
func (c *Client) ListAddresses(ctx context.Context, project string) ([]AddressCountry, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/addresses", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[AddressCountry](raw, "addresses")
}

// BackupPolicyInput is the schedule of a server's backups.
type BackupPolicyInput struct {
	Every    string `json:"every"`
	At       string `json:"at"`
	Weekdays []int  `json:"weekdays"`
	Timezone string `json:"timezone"`
	Keep     int    `json:"keep"`
	Enabled  *bool  `json:"enabled"`
}

// BackupPolicy is the schedule of a server's backups.
type BackupPolicy struct {
	ID         string `json:"id"`
	Every      string `json:"every"`
	At         string `json:"at"`
	Weekdays   []int  `json:"weekdays"`
	Timezone   string `json:"timezone"`
	Keep       int    `json:"keep"`
	Enabled    bool   `json:"enabled"`
	NextRunAt  string `json:"next_run_at"`
	LastStatus string `json:"last_status"`
}

// ServerBackups is a server's backup schedule and copies.
type ServerBackups struct {
	Policy  *BackupPolicy `json:"policy"`
	MaxKeep int           `json:"max_keep"`
}

// GetBackups reads a server's backup schedule.
func (c *Client) GetBackups(ctx context.Context, project, id string) (ServerBackups, error) {
	var out ServerBackups
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/cloud/vps/" + url.PathEscape(id) + "/backups", Project: project}, &out)
	return out, err
}

// SaveBackupPolicy sets a server's backup schedule.
func (c *Client) SaveBackupPolicy(ctx context.Context, project, id string, in BackupPolicyInput) (BackupPolicy, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPut, Path: "/cloud/vps/" + url.PathEscape(id) + "/backups/policy", Body: in, Project: project})
	if err != nil {
		return BackupPolicy{}, err
	}
	return DecodeObject[BackupPolicy](raw, "policy")
}

// DeleteBackupPolicy drops a server's backup schedule with its copies.
func (c *Client) DeleteBackupPolicy(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/vps/" + url.PathEscape(id) + "/backups/policy", Project: project}, nil)
}

// PublicIPAssignment is a public address assigned to a server (on Proxmox a
// 1:1 NAT: the server itself only sees its private address).
type PublicIPAssignment struct {
	AssignmentID FlexString `json:"assignment_id"`
	Address      string     `json:"address"`
	VPSServerID  FlexString `json:"vps_server_id"`
	// Status is planned | applied | error.
	Status  string `json:"status"`
	Error   string `json:"error"`
	Country string `json:"country"`
	Family  int    `json:"family"`
}

// ListPublicIPAssignments lists the public addresses assigned to the
// project's servers.
func (c *Client) ListPublicIPAssignments(ctx context.Context, project string) ([]PublicIPAssignment, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/proxy/networks/public-ips/vps", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[PublicIPAssignment](raw, "addresses")
}

// ServerPublicIPv4 lists the public IPv4 addresses of a server: the ones
// assigned to it (NAT) and the ones its own cards carry.
func (c *Client) ServerPublicIPv4(ctx context.Context, project string, v VPS) ([]string, error) {
	assigned, err := c.ListPublicIPAssignments(ctx, project)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range assigned {
		if a.VPSServerID.String() != v.ID.String() || a.Address == "" || a.Status == "error" || a.Family == 6 {
			continue
		}
		if ip := net.ParseIP(a.Address); ip != nil && ip.To4() != nil && !seen[ip.String()] {
			seen[ip.String()] = true
			out = append(out, ip.String())
		}
	}
	for _, ip := range v.PublicIPv4() {
		if !seen[ip] {
			seen[ip] = true
			out = append(out, ip)
		}
	}
	return out, nil
}
