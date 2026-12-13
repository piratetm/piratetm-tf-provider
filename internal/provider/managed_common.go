package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/piratetm/piratetm-tf-provider/internal/client"
)

// managedName is the name rule of managed clusters and servers.
var managedName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)

// managedState is what a wait reads of a managed resource.
type managedState struct {
	status  string
	message string
	op      *client.ManagedOperation
	gone    bool
}

// Ready statuses of managed resources: up (degraded is up with warnings).
var managedUp = map[string]bool{"ready": true, "degraded": true, "running": true, "active": true}

// waitManagedUp polls until the resource is up and its operation finished.
func waitManagedUp(ctx context.Context, read func(context.Context) (managedState, error)) error {
	return waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		st, err := read(ctx)
		if err != nil {
			if client.IsNotFound(err) {
				return false, nil
			}
			return false, err
		}
		if st.status == "failed" {
			return false, fmt.Errorf("the service failed: %s", failureText(st))
		}
		if st.op != nil && st.op.Status == "failed" && st.op.Kind == "bootstrap" {
			return false, fmt.Errorf("the service failed to start: %s", failureText(st))
		}
		return managedUp[st.status] && st.op.Terminal(), nil
	})
}

// waitManagedOp polls until the resource's running operation finishes; a
// failed one is an error.
func waitManagedOp(ctx context.Context, read func(context.Context) (managedState, error)) error {
	return waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		st, err := read(ctx)
		if err != nil {
			return false, err
		}
		if !st.op.Terminal() {
			return false, nil
		}
		if st.op != nil && (st.op.Status == "failed" || st.op.Status == "cancelled") {
			return false, fmt.Errorf("the %s operation %s: %s", st.op.Kind, st.op.Status, failureText(st))
		}
		return true, nil
	})
}

// waitManagedGone polls until the resource is gone (404).
func waitManagedGone(ctx context.Context, read func(context.Context) (managedState, error)) error {
	return waitFor(ctx, pollInterval, func(ctx context.Context) (bool, error) {
		_, err := read(ctx)
		if client.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
}

func failureText(st managedState) string {
	for _, s := range []string{st.message, opError(st.op)} {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return "no reason was reported (see the service in the customer area)"
}

func opError(op *client.ManagedOperation) string {
	if op == nil {
		return ""
	}
	return op.Error
}

// idOrNull is the id of a reference, null when there is none.
func idOrNull(ref *client.IDName) types.String {
	if ref == nil || ref.ID == "" {
		return types.StringNull()
	}
	return types.StringValue(ref.ID)
}

func locationOrNull(l *client.Location) types.String {
	if l == nil || l.ID == "" {
		return types.StringNull()
	}
	return types.StringValue(l.ID)
}

// keepIfNull keeps the prior value when the platform reports none.
func keepIfNull(prior, read types.String) types.String {
	if read.IsNull() && !prior.IsUnknown() {
		return prior
	}
	return read
}
