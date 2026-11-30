package aicmd

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
)

func TestTicketUpdateBaseBranches(t *testing.T) {
	c, _ := byTool("ticket_update")
	schema, err := jsonschema.ForType(c.Input, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := schema.Properties["base_branches"]; s == nil || (s.Type != "array" && !slices.Contains(s.Types, "array")) || s.Items == nil || s.Items.Type != "string" {
		t.Fatal("base_branches must be an array of PROJECT=BRANCH strings in the MCP input")
	}
	patched := false
	client := apiclient.NewWithTransport(apiclient.HandlerTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tickets/7" {
			t.Errorf("unexpected path %s", r.URL)
		}
		switch r.Method {
		case http.MethodPatch:
			patched = true
			var body api.UpdateTicket
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			want := api.UpdateTicket{BaseBranches: api.Some(map[string]string{"api": "release/v2", "web": "feature/a=b,c"})}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("patch = %+v, want %+v", body, want)
			}
		case http.MethodGet:
			if !patched {
				t.Error("ticket read before its base branches were updated")
			}
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
		json.NewEncoder(w).Encode(api.Ticket{TicketSummary: api.TicketSummary{Number: 7, Type: api.TypeStory, Column: api.ColumnPlanning, Title: "Work"}})
	})), "")
	input := proxyTestInput(c, `{"ticket":7,"base_branches":[" api = release/v2 ","web=feature/a=b,c"]}`, t)
	result, err := c.Run(context.Background(), client, input)
	if err != nil || !patched || result.Text != "#7 story planning Work\n" {
		t.Fatalf("patched = %t, result = %+v, error = %v", patched, result, err)
	}
}

func TestTicketUpdateBaseBranchesInvalidBeforeWriting(t *testing.T) {
	c, _ := byTool("ticket_update")
	for _, tc := range []struct {
		input, want string
	}{
		{`{"base_branches":["main"]}`, "PROJECT=BRANCH"},
		{`{"base_branches":["=main"]}`, "PROJECT=BRANCH"},
		{`{"base_branches":["api= "]}`, "PROJECT=BRANCH"},
		{`{"base_branches":["api=main"," api =release"]}`, "more than once"},
		{`{"base_branches":["api=main"],"no_project":true}`, "--no-project"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			client := apiclient.NewWithTransport(apiclient.HandlerTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("invalid input sent a request: %s %s", r.Method, r.URL)
			})), "")
			input := proxyTestInput(c, strings.TrimSuffix(tc.input, "}")+`,"ticket":7,"description":"must not be stored"}`, t)
			_, err := c.Run(context.Background(), client, input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
