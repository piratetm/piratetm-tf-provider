package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// Firewalls (network security). Every write is an operation of the
// platform: done within about a minute the call answers its result, else
// 202 {"queued": true, "operation": {...}} — and when the platform takes
// longer than the gateway waits, the call answers 502 cloud_unavailable
// while the operation goes on. Writes return the operation to follow in the
// first case and IsPendingWrite errors in the last.

// FirewallTargets are the sources (ingress) or destinations (egress) of a rule.
type FirewallTargets struct {
	Addresses   []string `json:"addresses,omitempty"`
	ListIDs     []string `json:"list_ids,omitempty"`
	StolopsTags []string `json:"stolops_tags,omitempty"`
}

// FirewallRule is a rule of a firewall group.
type FirewallRule struct {
	ID               FlexString      `json:"id"`
	GroupID          FlexString      `json:"group_id"`
	Name             string          `json:"name"`
	Description      string          `json:"description"`
	Direction        string          `json:"direction"`
	Protocol         string          `json:"protocol"`
	Action           string          `json:"action"`
	PortFrom         *FlexInt        `json:"port_from"`
	PortTo           *FlexInt        `json:"port_to"`
	Targets          FirewallTargets `json:"targets"`
	Enabled          bool            `json:"enabled"`
	Position         int             `json:"position"`
	ProviderRuleID   string          `json:"provider_rule_id"`
	ApplyError       string          `json:"apply_error"`
	AppliedAddresses []string        `json:"applied_addresses"`
	ListWarnings     []string        `json:"list_warnings"`
}

// State tells whether the rule is in force: applied, failed, pending or disabled.
func (r FirewallRule) State() string {
	switch {
	case !r.Enabled:
		return "disabled"
	case r.ApplyError != "":
		return "failed"
	case r.ProviderRuleID != "":
		return "applied"
	}
	return "pending"
}

// FirewallAttachment is a server bound to a group.
type FirewallAttachment struct {
	ID           FlexString `json:"id"`
	ResourceType string     `json:"resource_type"`
	ResourceID   string     `json:"resource_id"`
	Source       string     `json:"source"`
}

// FirewallPlacementNetwork is a network a placement follows.
type FirewallPlacementNetwork struct {
	ID string `json:"id"`
}

// FirewallPlacement is the selector of the servers a group follows.
type FirewallPlacement struct {
	AllVPS          bool                       `json:"all_vps,omitempty"`
	Tags            []string                   `json:"tags,omitempty"`
	ExcludeTags     []string                   `json:"exclude_tags,omitempty"`
	VPSIDs          []string                   `json:"vps_ids,omitempty"`
	ExcludeVPSIDs   []string                   `json:"exclude_vps_ids,omitempty"`
	Networks        []FirewallPlacementNetwork `json:"networks,omitempty"`
	ExcludeNetworks []FirewallPlacementNetwork `json:"exclude_networks,omitempty"`
}

// FirewallGroup is a firewall group with its rules and attached servers.
type FirewallGroup struct {
	ID           FlexString           `json:"id"`
	Name         string               `json:"name"`
	Description  string               `json:"description"`
	CanDeny      bool                 `json:"can_deny"`
	RulesOrdered bool                 `json:"rules_ordered"`
	Placement    FirewallPlacement    `json:"placement"`
	Rules        []FirewallRule       `json:"rules"`
	Attachments  []FirewallAttachment `json:"attachments"`
	Locations    []Location           `json:"locations"`
}

// NSOperation is an operation of the network security service.
type NSOperation struct {
	ID      FlexString `json:"id"`
	GroupID FlexString `json:"group_id"`
	RuleID  FlexString `json:"rule_id"`
	Kind    string     `json:"kind"`
	Status  string     `json:"status"`
	Error   string     `json:"error"`
}

// Operation statuses.
const (
	OperationQueued  = "queued"
	OperationRunning = "running"
	OperationDone    = "done"
	OperationFailed  = "failed"
)

// IsPendingWrite reports a write the gateway stopped waiting for while the
// platform goes on with it (502 cloud_unavailable): the caller re-reads the
// state instead of repeating the write.
func IsPendingWrite(err error) bool {
	e, ok := AsError(err)
	return ok && e.StatusCode == http.StatusBadGateway && e.Code == "cloud_unavailable"
}

const nsBase = "/cloud/proxy/network-security"

// nsWrite sends a firewall write: the answer body, or the operation when the
// platform queued it.
func (c *Client) nsWrite(ctx context.Context, project, method, path string, body any) ([]byte, *NSOperation, error) {
	raw, err := c.DoRaw(ctx, Request{Method: method, Path: nsBase + path, Body: body, Project: project})
	if err != nil {
		return nil, nil, err
	}
	var queued struct {
		Queued    bool         `json:"queued"`
		Operation *NSOperation `json:"operation"`
	}
	if json.Unmarshal(raw, &queued) == nil && queued.Queued && queued.Operation != nil {
		return raw, queued.Operation, nil
	}
	return raw, nil, nil
}

// ListFirewallGroups lists the firewall groups of the project with their
// rules and attachments.
func (c *Client) ListFirewallGroups(ctx context.Context, project string) ([]FirewallGroup, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: nsBase + "/firewalls/groups", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[FirewallGroup](raw, "groups")
}

// GetFirewallGroup finds a group of the project by id.
func (c *Client) GetFirewallGroup(ctx context.Context, project, id string) (FirewallGroup, error) {
	groups, err := c.ListFirewallGroups(ctx, project)
	if err != nil {
		return FirewallGroup{}, err
	}
	for _, g := range groups {
		if g.ID.String() == id {
			return g, nil
		}
	}
	return FirewallGroup{}, notFound(http.MethodGet, nsBase+"/firewalls/groups/"+id, "resource_not_found", "no such firewall group")
}

// FirewallGroupInput creates or renames a group.
type FirewallGroupInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Location    string `json:"location,omitempty"`
}

// CreateFirewallGroup creates a group: the group, or the operation making it.
func (c *Client) CreateFirewallGroup(ctx context.Context, project string, in FirewallGroupInput) (FirewallGroup, *NSOperation, error) {
	raw, op, err := c.nsWrite(ctx, project, http.MethodPost, "/firewalls/groups", in)
	if err != nil || op != nil {
		return FirewallGroup{}, op, err
	}
	g, err := DecodeObject[FirewallGroup](raw, "group")
	return g, nil, err
}

// UpdateFirewallGroup renames a group or changes its description.
func (c *Client) UpdateFirewallGroup(ctx context.Context, project, id string, in FirewallGroupInput) (*NSOperation, error) {
	in.Location = ""
	_, op, err := c.nsWrite(ctx, project, http.MethodPut, "/firewalls/groups/"+url.PathEscape(id), in)
	return op, err
}

// DeleteFirewallGroup deletes a group (servers are detached first).
func (c *Client) DeleteFirewallGroup(ctx context.Context, project, id string) (*NSOperation, error) {
	_, op, err := c.nsWrite(ctx, project, http.MethodDelete, "/firewalls/groups/"+url.PathEscape(id), nil)
	return op, err
}

// FirewallRuleInput is the whole desired state of a rule (an update replaces
// everything; ports are null for icmp and all).
type FirewallRuleInput struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Direction   string          `json:"direction"`
	Protocol    string          `json:"protocol"`
	Action      string          `json:"action"`
	PortFrom    *int            `json:"port_from"`
	PortTo      *int            `json:"port_to"`
	Targets     FirewallTargets `json:"targets"`
}

// CreateFirewallRule adds a rule to a group: the rule, or the operation making it.
func (c *Client) CreateFirewallRule(ctx context.Context, project, group string, in FirewallRuleInput) (FirewallRule, *NSOperation, error) {
	raw, op, err := c.nsWrite(ctx, project, http.MethodPost, "/firewalls/groups/"+url.PathEscape(group)+"/rules", in)
	if err != nil || op != nil {
		return FirewallRule{}, op, err
	}
	r, err := DecodeObject[FirewallRule](raw, "rule")
	return r, nil, err
}

// UpdateFirewallRule replaces a rule.
func (c *Client) UpdateFirewallRule(ctx context.Context, project, rule string, in FirewallRuleInput) (*NSOperation, error) {
	_, op, err := c.nsWrite(ctx, project, http.MethodPut, "/firewalls/rules/"+url.PathEscape(rule), in)
	return op, err
}

// SetFirewallRuleEnabled turns a rule on or off.
func (c *Client) SetFirewallRuleEnabled(ctx context.Context, project, rule string, enabled bool) (*NSOperation, error) {
	_, op, err := c.nsWrite(ctx, project, http.MethodPut, "/firewalls/rules/"+url.PathEscape(rule)+"/enabled",
		map[string]bool{"enabled": enabled})
	return op, err
}

// DeleteFirewallRule deletes a rule.
func (c *Client) DeleteFirewallRule(ctx context.Context, project, rule string) (*NSOperation, error) {
	_, op, err := c.nsWrite(ctx, project, http.MethodDelete, "/firewalls/rules/"+url.PathEscape(rule), nil)
	return op, err
}

// AttachFirewallGroup binds a server (by its server_id key) to a group.
func (c *Client) AttachFirewallGroup(ctx context.Context, project, group, serverID string) (*NSOperation, error) {
	_, op, err := c.nsWrite(ctx, project, http.MethodPost, "/firewalls/groups/"+url.PathEscape(group)+"/attach",
		map[string]string{"resource_type": "vps", "resource_id": serverID})
	return op, err
}

// DetachFirewallGroup unbinds a server from a group.
func (c *Client) DetachFirewallGroup(ctx context.Context, project, group, serverID string) (*NSOperation, error) {
	_, op, err := c.nsWrite(ctx, project, http.MethodPost, "/firewalls/groups/"+url.PathEscape(group)+"/detach",
		map[string]string{"resource_type": "vps", "resource_id": serverID})
	return op, err
}

// SetFirewallPlacement replaces the selector of the servers a group follows
// (servers it no longer selects are detached, manually attached ones too).
func (c *Client) SetFirewallPlacement(ctx context.Context, project, group string, p FirewallPlacement) (*NSOperation, error) {
	_, op, err := c.nsWrite(ctx, project, http.MethodPut, "/firewalls/groups/"+url.PathEscape(group)+"/placement", p)
	return op, err
}

// GetNSOperation finds an operation among the project's latest ones.
func (c *Client) GetNSOperation(ctx context.Context, project, id string) (NSOperation, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: nsBase + "/operations", Query: url.Values{"limit": {"200"}},
		Project: project})
	if err != nil {
		return NSOperation{}, err
	}
	ops, err := DecodeList[NSOperation](raw, "operations")
	if err != nil {
		return NSOperation{}, err
	}
	for _, op := range ops {
		if op.ID.String() == id {
			return op, nil
		}
	}
	return NSOperation{}, notFound(http.MethodGet, nsBase+"/operations/"+id, "operation_not_found", "no such operation")
}
