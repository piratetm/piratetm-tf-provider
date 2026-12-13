package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Network is a private network of a project: its own network of a location
// (Default, id "default:<cluster>") or one the customer made.
type Network struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Default   bool       `json:"default"`
	Locations []Location `json:"locations"`
	CIDR      string     `json:"cidr"`
	Status    string     `json:"status"`
	Error     string     `json:"error"`
	Servers   int        `json:"servers"`
	CreatedAt *time.Time `json:"created_at"`
}

// Network statuses.
const (
	NetworkPending  = "pending"
	NetworkCreating = "creating"
	NetworkReady    = "ready"
	NetworkFailed   = "failed"
	NetworkDeleting = "deleting"
)

// NetworkInput is a new network of a location.
type NetworkInput struct {
	Title    string `json:"title"`
	Location string `json:"location"`
}

// ListNetworks lists the networks of the project.
func (c *Client) ListNetworks(ctx context.Context, project string) ([]Network, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/networks", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[Network](raw, "networks")
}

// GetNetwork finds a network of the project by id.
func (c *Client) GetNetwork(ctx context.Context, project, id string) (Network, error) {
	items, err := c.ListNetworks(ctx, project)
	if err != nil {
		return Network{}, err
	}
	for _, n := range items {
		if n.ID == id {
			return n, nil
		}
	}
	return Network{}, notFound(http.MethodGet, "/cloud/networks/"+id, "network_not_found", "no such network in the project")
}

// CreateNetwork orders a network (made in the background).
func (c *Client) CreateNetwork(ctx context.Context, project string, in NetworkInput) (Network, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/networks", Body: in, Project: project})
	if err != nil {
		return Network{}, err
	}
	return DecodeObject[Network](raw, "network")
}

// DeleteNetwork deletes a network no server sits on (removed in the background).
func (c *Client) DeleteNetwork(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/networks/" + url.PathEscape(id), Project: project}, nil)
}

// SSHKey is a public key of the project servers can be created with.
type SSHKey struct {
	ID          FlexString `json:"id"`
	Name        string     `json:"name"`
	PublicKey   string     `json:"public_key"`
	Fingerprint string     `json:"fingerprint"`
	CreatedAt   string     `json:"created_at"`
}

// ListSSHKeys lists the SSH keys of the project.
func (c *Client) ListSSHKeys(ctx context.Context, project string) ([]SSHKey, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/proxy/ssh-keys", Project: project})
	if err != nil {
		return nil, err
	}
	return DecodeList[SSHKey](raw, "ssh_keys", "keys")
}

// GetSSHKey finds an SSH key of the project by id.
func (c *Client) GetSSHKey(ctx context.Context, project, id string) (SSHKey, error) {
	items, err := c.ListSSHKeys(ctx, project)
	if err != nil {
		return SSHKey{}, err
	}
	for _, k := range items {
		if k.ID.String() == id {
			return k, nil
		}
	}
	return SSHKey{}, notFound(http.MethodGet, "/cloud/proxy/ssh-keys/"+id, "ssh_key_not_found", "no such SSH key in the project")
}

// CreateSSHKey adds a public key to the project.
func (c *Client) CreateSSHKey(ctx context.Context, project, name, publicKey string) (SSHKey, error) {
	body := map[string]string{"name": name, "public_key": strings.TrimSpace(publicKey)}
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/proxy/ssh-keys", Body: body, Project: project})
	if err != nil {
		return SSHKey{}, err
	}
	return DecodeObject[SSHKey](raw, "ssh_key", "key")
}

// DeleteSSHKey removes a key (servers made with it keep it).
func (c *Client) DeleteSSHKey(ctx context.Context, project, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/proxy/ssh-keys/" + url.PathEscape(id), Project: project}, nil)
}

// ParseID turns a numeric identifier into an int (0 — not one).
func ParseID(id string) int {
	n, err := strconv.Atoi(strings.TrimSpace(id))
	if err != nil || n < 0 {
		return 0
	}
	return n
}
