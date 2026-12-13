package client

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Project is a cloud project as the projects list shows it.
type Project struct {
	ID          string    `json:"project_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	ImageURL    string    `json:"image_url"`
	Own         bool      `json:"own"`
	Default     bool      `json:"default"`
	Role        string    `json:"role"`
	OwnerEmail  string    `json:"owner_email"`
	Status      string    `json:"status"`
	Currency    string    `json:"currency"`
	CreatedAt   time.Time `json:"created_at"`
}

// Project statuses.
const (
	ProjectBootstrapping = "bootstrapping"
	ProjectReady         = "ready"
	ProjectSuspended     = "suspended"
	ProjectDeleting      = "deleting"
	ProjectDeleted       = "deleted"
	ProjectFailed        = "failed"
)

// CurrentProject is the project a call works in (GET /cloud/project).
type CurrentProject struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Currency    string `json:"currency"`
	Error       string `json:"error"`
}

// ProjectInput creates or changes a project (nil fields are kept).
type ProjectInput struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}

// CurrentProject reads the project a call naming project works in ("" — the
// client's project or the account's default one).
func (c *Client) CurrentProject(ctx context.Context, project string) (CurrentProject, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/project", Project: project})
	if err != nil {
		return CurrentProject{}, err
	}
	return DecodeObject[CurrentProject](raw, "project")
}

// ListProjects lists the account's own projects of the brand and the team
// projects it was invited to.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodGet, Path: "/cloud/projects"})
	if err != nil {
		return nil, err
	}
	return DecodeList[Project](raw)
}

// GetProject finds a project by id in the list (404 when it is not there).
func (c *Client) GetProject(ctx context.Context, id string) (Project, error) {
	items, err := c.ListProjects(ctx)
	if err != nil {
		return Project{}, err
	}
	for _, p := range items {
		if p.ID == id {
			return p, nil
		}
	}
	return Project{}, notFound(http.MethodGet, "/cloud/projects/"+id, "project_not_found", "no such project")
}

// CreateProject starts a new project (it bootstraps for a few minutes).
func (c *Client) CreateProject(ctx context.Context, in ProjectInput) (Project, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPost, Path: "/cloud/projects", Body: in})
	if err != nil {
		return Project{}, err
	}
	return DecodeObject[Project](raw, "project")
}

// UpdateProject renames a project or changes its description.
func (c *Client) UpdateProject(ctx context.Context, id string, in ProjectInput) (Project, error) {
	raw, err := c.DoRaw(ctx, Request{Method: http.MethodPatch, Path: "/cloud/projects/" + url.PathEscape(id), Body: in})
	if err != nil {
		return Project{}, err
	}
	return DecodeObject[Project](raw, "project")
}

// DeleteProject deletes an empty project (it goes away in the background).
func (c *Client) DeleteProject(ctx context.Context, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: "/cloud/projects/" + url.PathEscape(id)}, nil)
}

func notFound(method, path, code, message string) *Error {
	return &Error{StatusCode: http.StatusNotFound, Code: code, Message: message, Method: method, Path: path}
}
