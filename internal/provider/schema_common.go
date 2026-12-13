package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// sshKeyPattern is an OpenSSH public key line.
var sshKeyPattern = regexp.MustCompile(`^(ssh-(rsa|dss|ed25519)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com) [A-Za-z0-9+/=]+( .*)?\s*$`)

// idAttribute is the computed id of a resource.
func idAttribute(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: description,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

// projectAttribute is the project a resource lives in. Left out, it is the
// provider's project_id, else the account's default project; a resource
// never moves between projects (a new project replaces it).
func projectAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: "Project the resource lives in. Defaults to the provider's `project_id`, " +
			"then to the account's default project. Changing it replaces the resource.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
			stringplanmodifier.RequiresReplaceIfConfigured(),
		},
	}
}

// computedString is a read-only string kept from the state between applies.
func computedString(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: description,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

// numericID is a numeric identifier.
var numericID = regexp.MustCompile(`^[0-9]+$`)

// domainPattern is a domain name (a trailing dot is allowed).
var domainPattern = regexp.MustCompile(`^([A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.?$`)

// countryCode is an ISO 3166 alpha-2 code (either case).
var countryCode = regexp.MustCompile(`^[A-Za-z]{2}$`)

// privateManaged marks, in a resource's private state, that the provider
// created it (or has applied its configuration once). An imported resource
// lacks the mark until its first apply: the create-time arguments its state
// cannot know are then adopted from the configuration instead of replacing it.
const privateManaged = "managed"

var privateTrue = []byte("true")

type privateGetter interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}

type privateSetter interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}

func managedHere(ctx context.Context, p privateGetter) bool {
	if p == nil {
		return false
	}
	v, diags := p.GetKey(ctx, privateManaged)
	return !diags.HasError() && string(v) == string(privateTrue)
}

func markManaged(ctx context.Context, p privateSetter, diags *diag.Diagnostics) {
	if p != nil {
		diags.Append(p.SetKey(ctx, privateManaged, privateTrue)...)
	}
}

// Replacement conditions of create-time arguments: a change replaces the
// resource, unless the resource was imported and has not been applied since
// (its state does not know the value yet).
func stateKnown(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() || managedHere(ctx, req.Private)
}

func setStateKnown(ctx context.Context, req planmodifier.SetRequest, resp *setplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() || managedHere(ctx, req.Private)
}

func listStateKnown(ctx context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() || managedHere(ctx, req.Private)
}

func int64StateKnown(ctx context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() || managedHere(ctx, req.Private)
}

func objectStateKnown(ctx context.Context, req planmodifier.ObjectRequest, resp *objectplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() || managedHere(ctx, req.Private)
}

// objectAsOptions reads a nested object, leaving unset fields null.
var objectAsOptions = basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true}
