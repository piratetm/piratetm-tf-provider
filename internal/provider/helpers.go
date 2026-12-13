package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

// resources and dataSources are every resource and data source of the
// provider (registered by their files' init functions).
var (
	resources   []func() resource.Resource
	dataSources []func() datasource.DataSource
)

func registerResource(f func() resource.Resource)       { resources = append(resources, f) }
func registerDataSource(f func() datasource.DataSource) { dataSources = append(dataSources, f) }

// base is embedded by every resource and data source: it receives the client.
type base struct {
	client *client.Client
}

func (b *base) configure(data any, diags *diag.Diagnostics) {
	if data == nil {
		return // the provider is not configured yet (validation)
	}
	pd, ok := data.(*providerData)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *providerData, got %T", data))
		return
	}
	b.client = pd.client
}

// Configure implements resource.ResourceWithConfigure.
func (b *base) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	b.configure(req.ProviderData, &resp.Diagnostics)
}

// dataBase is base for data sources (their Configure has another signature).
type dataBase struct {
	base
}

// Configure implements datasource.DataSourceWithConfigure.
func (b *dataBase) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	b.configure(req.ProviderData, &resp.Diagnostics)
}

// project resolves the project a resource works in: its own project_id,
// else the provider's, else the account's default project.
func (b *base) project(ctx context.Context, value types.String) (string, error) {
	if !value.IsNull() && !value.IsUnknown() && strings.TrimSpace(value.ValueString()) != "" {
		return strings.TrimSpace(value.ValueString()), nil
	}
	return b.client.DefaultProject(ctx)
}

// addError reports a failed API call.
func addError(diags *diag.Diagnostics, summary string, err error) {
	if err == nil {
		return
	}
	detail := err.Error()
	if e, ok := client.AsError(err); ok {
		switch e.StatusCode {
		case 401:
			detail += "\n\nThe API token is invalid, revoked or expired: issue a new one in the customer area (Profile → API tokens)."
		case 403:
			if e.Code == "token_read_only" {
				detail += "\n\nThis is a read-only API token: changes need a write token."
			}
		case 402, 409:
			if strings.Contains(e.Code, "runway") || strings.Contains(e.Code, "balance") {
				detail += "\n\nTop up the balance of the account: new resources need enough balance for some hours of work."
			}
		}
	}
	diags.AddError(summary, detail)
}

// errWaitTimeout is a wait that ran out of time.
var errWaitTimeout = errors.New("timed out")

// waitFor polls check every interval until it reports done, fails, or ctx
// ends. The first check runs at once.
func waitFor(ctx context.Context, interval time.Duration, check func(context.Context) (bool, error)) error {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return errWaitTimeout
			}
			return ctx.Err()
		case <-t.C:
		}
		done, err := check(ctx)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		t.Reset(interval)
	}
}

// pollInterval is how often waits poll (tests shorten it).
var pollInterval = 5 * time.Second

// stringList converts a []string into a types.List of strings.
func stringList(values []string) types.List {
	elems := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	return types.ListValueMust(types.StringType, elems)
}

// stringSet converts a []string into a types.Set of strings.
func stringSet(values []string) types.Set {
	elems := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, elems)
}

// listStrings reads a types.List or types.Set of strings.
func listStrings(ctx context.Context, v interface {
	IsNull() bool
	IsUnknown() bool
	ElementsAs(context.Context, any, bool) diag.Diagnostics
}, diags *diag.Diagnostics) []string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	var out []string
	d := v.ElementsAs(ctx, &out, false)
	if diags != nil {
		diags.Append(d...)
	}
	return out
}

// importParts splits an import id of n parts joined by "/"; the project may
// lead it (n+1 parts).
func importParts(id string, n int) (project string, parts []string, err error) {
	all := strings.Split(strings.TrimSpace(id), "/")
	for _, p := range all {
		if p == "" {
			return "", nil, fmt.Errorf("the import id %q has an empty part", id)
		}
	}
	switch len(all) {
	case n:
		return "", all, nil
	case n + 1:
		return all[0], all[1:], nil
	}
	return "", nil, fmt.Errorf("the import id %q must have %d part(s) joined by \"/\", optionally led by the project id", id, n)
}

// optString is a types.String of a possibly empty value ("" — null).
func optString(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}
