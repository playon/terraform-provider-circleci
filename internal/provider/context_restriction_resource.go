package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces
var _ resource.Resource = &ContextRestrictionResource{}
var _ resource.ResourceWithImportState = &ContextRestrictionResource{}

func NewContextRestrictionResource() resource.Resource {
	return &ContextRestrictionResource{}
}

// ContextRestrictionResource manages one restriction on a CircleCI context.
//
// The generated SDK has no restriction operations, so this resource calls the
// v2 API directly through the provider's authenticated HTTP client.
type ContextRestrictionResource struct {
	client *CircleciAPIClient
}

type ContextRestrictionResourceModel struct {
	Id        types.String `tfsdk:"id"`
	ContextId types.String `tfsdk:"context_id"`
	Type      types.String `tfsdk:"type"`
	Value     types.String `tfsdk:"value"`
	Name      types.String `tfsdk:"name"`
}

// contextRestriction is the API representation of a restriction.
type contextRestriction struct {
	ID    string `json:"id"`
	Type  string `json:"restriction_type"`
	Value string `json:"restriction_value"`
	Name  string `json:"name"`
}

type contextRestrictionPayload struct {
	Type  string `json:"restriction_type"`
	Value string `json:"restriction_value"`
}

type contextRestrictionList struct {
	Items         []contextRestriction `json:"items"`
	NextPageToken string               `json:"next_page_token"`
}

func (r *ContextRestrictionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_context_restriction"
}

func (r *ContextRestrictionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a restriction on a context. " +
			"A job may use a restricted context only if every restriction type set on the context passes " +
			"(`group`, `project` and `expression` restrictions combine with logical AND). " +
			"The API cannot update a restriction, so changing any attribute replaces the resource.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Read-only unique identifier, set as {context_id}/{restriction_id}",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"context_id": schema.StringAttribute{
				MarkdownDescription: "ID of the context",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Type of the restriction: `project`, `expression` or `group`",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("project", "expression", "group"),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"value": schema.StringAttribute{
				MarkdownDescription: "Value of the restriction. A project UUID for `project`, " +
					"a group UUID for `group`, or the expression rule for `expression`",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Read-only name of the project or group; empty for expressions",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// Configure adds the provider configured client to the resource.
func (r *ContextRestrictionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*CircleciAPIClient)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *CircleciAPIClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	r.client = client
}

func (r *ContextRestrictionResource) restrictionsURL(contextId string) string {
	return fmt.Sprintf("https://%s/api/v2/context/%s/restrictions", r.client.Hostname, url.PathEscape(contextId))
}

// do sends the request and returns the body and status code. Any status of 400
// or above is returned as an error, with the status code still set.
func (r *ContextRestrictionResource) do(ctx context.Context, method, target string, payload any) ([]byte, int, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(b)
	}

	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, 0, err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")

	res, err := r.client.V1Client.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, res.StatusCode, err
	}
	if res.StatusCode >= 400 {
		return data, res.StatusCode, fmt.Errorf("%s %s: status %d: %s", method, target, res.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, res.StatusCode, nil
}

// find lists the context's restrictions, following pagination, and returns the one with the given id.
// It returns nil, nil when the restriction (or the whole context) no longer exists.
func (r *ContextRestrictionResource) find(ctx context.Context, contextId, restrictionId string) (*contextRestriction, error) {
	pageToken := ""
	for {
		target := r.restrictionsURL(contextId)
		if pageToken != "" {
			target += "?page-token=" + url.QueryEscape(pageToken)
		}
		data, status, err := r.do(ctx, http.MethodGet, target, nil)
		if status == http.StatusNotFound {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}

		var list contextRestrictionList
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, fmt.Errorf("could not decode restrictions of context %s: %w", contextId, err)
		}
		for i := range list.Items {
			if list.Items[i].ID == restrictionId {
				return &list.Items[i], nil
			}
		}
		if list.NextPageToken == "" {
			return nil, nil
		}
		pageToken = list.NextPageToken
	}
}

// Create creates the resource and sets the initial Terraform state.
func (r *ContextRestrictionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ContextRestrictionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	contextId := plan.ContextId.ValueString()
	payload := contextRestrictionPayload{
		Type:  plan.Type.ValueString(),
		Value: plan.Value.ValueString(),
	}

	data, _, err := r.do(ctx, http.MethodPost, r.restrictionsURL(contextId), payload)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating context restriction",
			fmt.Sprintf("Could not create %s restriction on context %s, unexpected error: %s", payload.Type, contextId, err),
		)
		return
	}

	var created contextRestriction
	if err := json.Unmarshal(data, &created); err != nil || created.ID == "" {
		resp.Diagnostics.AddError(
			"Error creating context restriction",
			fmt.Sprintf("Could not read the created restriction from the API response: %s", data),
		)
		return
	}

	plan.Id = types.StringValue(fmt.Sprintf("%s/%s", contextId, created.ID))
	plan.Name = types.StringValue(created.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read refreshes the Terraform state with the latest data.
func (r *ContextRestrictionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ContextRestrictionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	contextId, restrictionId, err := splitContextRestrictionId(state.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid context restriction id", err.Error())
		return
	}

	found, err := r.find(ctx, contextId, restrictionId)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading context restriction",
			fmt.Sprintf("Could not read restriction %s, unexpected error: %s", state.Id.ValueString(), err),
		)
		return
	}
	if found == nil {
		tflog.Warn(ctx, fmt.Sprintf("Context restriction no longer found: %s", state.Id.ValueString()))
		resp.State.RemoveResource(ctx)
		return
	}

	state.ContextId = types.StringValue(contextId)
	state.Type = types.StringValue(found.Type)
	state.Value = types.StringValue(found.Value)
	state.Name = types.StringValue(found.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never reached with changes: every configurable attribute forces replacement.
func (r *ContextRestrictionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ContextRestrictionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *ContextRestrictionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ContextRestrictionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	contextId, restrictionId, err := splitContextRestrictionId(state.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid context restriction id", err.Error())
		return
	}

	target := fmt.Sprintf("%s/%s", r.restrictionsURL(contextId), url.PathEscape(restrictionId))
	_, status, err := r.do(ctx, http.MethodDelete, target, nil)
	if status == http.StatusNotFound {
		tflog.Warn(ctx, fmt.Sprintf("Context restriction no longer found: %s", state.Id.ValueString()))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting context restriction",
			fmt.Sprintf("Could not delete restriction %s, unexpected error: %s", state.Id.ValueString(), err),
		)
	}
}

// ImportState accepts {context_id}/{restriction_id}; Read fills in the rest.
func (r *ContextRestrictionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	contextId, _, err := splitContextRestrictionId(req.ID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Unexpected Import Identifier",
			fmt.Sprintf("Expected import identifier with format: context_id/restriction_id. Got: %q", req.ID),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("context_id"), contextId)...)
}

func splitContextRestrictionId(id string) (contextId, restrictionId string, err error) {
	parts := strings.Split(id, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("expected id with format context_id/restriction_id, got %q", id)
	}
	return parts[0], parts[1], nil
}
