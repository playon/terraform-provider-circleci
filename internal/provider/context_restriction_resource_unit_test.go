package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// These tests run the resource against a local TLS server, so they need no CircleCI
// credentials and never touch a real context. They are not acceptance tests.

const testRestrictionContext = "ffe1a3f8-330b-4cc6-a20d-9e17e25795a8"

func newTestRestrictionResource(t *testing.T, handler http.HandlerFunc) (*ContextRestrictionResource, resource.SchemaResponse) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)

	r := &ContextRestrictionResource{
		client: &CircleciAPIClient{
			V1Client: server.Client(),
			Hostname: strings.TrimPrefix(server.URL, "https://"),
		},
	}
	var sch resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sch)
	return r, sch
}

// restrictionValue builds a raw object value; omitted attributes are null.
func restrictionValue(sch resource.SchemaResponse, attrs map[string]string) tftypes.Value {
	objType := sch.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		if v, ok := attrs[name]; ok {
			vals[name] = tftypes.NewValue(typ, v)
		} else {
			vals[name] = tftypes.NewValue(typ, nil)
		}
	}
	return tftypes.NewValue(objType, vals)
}

func restrictionState(sch resource.SchemaResponse, attrs map[string]string) tfsdk.State {
	return tfsdk.State{Schema: sch.Schema, Raw: restrictionValue(sch, attrs)}
}

func stateAttr(t *testing.T, state tfsdk.State, name string) string {
	t.Helper()
	var obj map[string]tftypes.Value
	if err := state.Raw.As(&obj); err != nil {
		t.Fatalf("state is not an object: %v", err)
	}
	v, ok := obj[name]
	if !ok || v.IsNull() {
		return ""
	}
	var s string
	if err := v.As(&s); err != nil {
		t.Fatalf("attribute %s: %v", name, err)
	}
	return s
}

func TestContextRestrictionCreate(t *testing.T) {
	var got map[string]string
	r, sch := newTestRestrictionResource(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/api/v2/context/"+testRestrictionContext+"/restrictions" {
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
		}
		body, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(body, &got)
		_, _ = w.Write([]byte(`{"id":"r-1","restriction_type":"project","restriction_value":"p-1","name":"hq-shared"}`))
	})

	plan := tfsdk.Plan{Schema: sch.Schema, Raw: restrictionValue(sch, map[string]string{
		"context_id": testRestrictionContext, "type": "project", "value": "p-1",
	})}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: restrictionValue(sch, nil)}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
	}
	if got["restriction_type"] != "project" || got["restriction_value"] != "p-1" {
		t.Errorf("wrong payload sent: %v", got)
	}
	if id := stateAttr(t, resp.State, "id"); id != testRestrictionContext+"/r-1" {
		t.Errorf("id = %q", id)
	}
	if name := stateAttr(t, resp.State, "name"); name != "hq-shared" {
		t.Errorf("name = %q", name)
	}
}

func TestContextRestrictionCreateError(t *testing.T) {
	r, sch := newTestRestrictionResource(t, func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"Permission denied"}`))
	})
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: restrictionValue(sch, map[string]string{
		"context_id": testRestrictionContext, "type": "expression", "value": "true",
	})}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: restrictionValue(sch, nil)}}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, &resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected an error diagnostic")
	}
	if !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "Permission denied") {
		t.Errorf("API message missing from diagnostic: %v", resp.Diagnostics)
	}
}

// An imported resource has only id and context_id; Read must fill the rest, and must
// find the restriction on a later page of the list.
func TestContextRestrictionReadImportedAcrossPages(t *testing.T) {
	r, sch := newTestRestrictionResource(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("page-token") == "" {
			_, _ = w.Write([]byte(`{"items":[{"id":"other","restriction_type":"group","restriction_value":"g","name":"All members"}],"next_page_token":"t2"}`))
			return
		}
		if req.URL.Query().Get("page-token") != "t2" {
			t.Errorf("unexpected page token %q", req.URL.Query().Get("page-token"))
		}
		_, _ = w.Write([]byte(`{"items":[{"id":"r-2","restriction_type":"expression","restriction_value":"x == 1"}],"next_page_token":""}`))
	})

	state := restrictionState(sch, map[string]string{"id": testRestrictionContext + "/r-2", "context_id": testRestrictionContext})
	resp := resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
	}
	if typ := stateAttr(t, resp.State, "type"); typ != "expression" {
		t.Errorf("type = %q", typ)
	}
	if v := stateAttr(t, resp.State, "value"); v != "x == 1" {
		t.Errorf("value = %q", v)
	}
}

// A restriction removed outside Terraform, or a deleted context, must drop out of state.
func TestContextRestrictionReadMissing(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"absent from list": func(w http.ResponseWriter, req *http.Request) {
			_, _ = w.Write([]byte(`{"items":[{"id":"other","restriction_type":"group","restriction_value":"g"}],"next_page_token":""}`))
		},
		"context 404": func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, sch := newTestRestrictionResource(t, handler)
			state := restrictionState(sch, map[string]string{
				"id": testRestrictionContext + "/r-3", "context_id": testRestrictionContext,
				"type": "project", "value": "p",
			})
			resp := resource.ReadResponse{State: state}
			r.Read(context.Background(), resource.ReadRequest{State: state}, &resp)

			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
			}
			if !resp.State.Raw.IsNull() {
				t.Error("resource should have been removed from state")
			}
		})
	}
}

func TestContextRestrictionReadError(t *testing.T) {
	r, sch := newTestRestrictionResource(t, func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	state := restrictionState(sch, map[string]string{"id": testRestrictionContext + "/r-4", "context_id": testRestrictionContext})
	resp := resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, &resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("a server error must not be treated as 'restriction gone'")
	}
	if resp.State.Raw.IsNull() {
		t.Error("state must be kept on a read error")
	}
}

func TestContextRestrictionDelete(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{"deleted", http.StatusOK, false},
		{"already gone", http.StatusNotFound, false},
		{"server error", http.StatusInternalServerError, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var method, path string
			r, sch := newTestRestrictionResource(t, func(w http.ResponseWriter, req *http.Request) {
				method, path = req.Method, req.URL.Path
				w.WriteHeader(tc.status)
			})
			state := restrictionState(sch, map[string]string{"id": testRestrictionContext + "/r-5", "context_id": testRestrictionContext})
			resp := resource.DeleteResponse{State: state}
			r.Delete(context.Background(), resource.DeleteRequest{State: state}, &resp)

			if method != http.MethodDelete || path != "/api/v2/context/"+testRestrictionContext+"/restrictions/r-5" {
				t.Errorf("unexpected request %s %s", method, path)
			}
			if resp.Diagnostics.HasError() != tc.wantErr {
				t.Errorf("error = %v, want error %v", resp.Diagnostics, tc.wantErr)
			}
		})
	}
}

func TestSplitContextRestrictionId(t *testing.T) {
	for _, bad := range []string{"", "ctx", "ctx/", "/r", "a/b/c"} {
		if _, _, err := splitContextRestrictionId(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	ctxId, rid, err := splitContextRestrictionId("c/r")
	if err != nil || ctxId != "c" || rid != "r" {
		t.Errorf("got %q %q %v", ctxId, rid, err)
	}
}
