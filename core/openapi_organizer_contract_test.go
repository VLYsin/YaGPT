package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOpenAPIOrganizerAdminContracts(t *testing.T) {
	b, e := os.ReadFile("assets/openapi.json")
	if e != nil {
		t.Fatal(e)
	}
	var d struct {
		Paths map[string]map[string]struct {
			Security    []map[string][]string
			RequestBody struct {
				Content map[string]struct {
					Schema struct {
						Properties map[string]struct{ Enum []json.RawMessage }
						Required   []string
					}
				}
			}
			Responses map[string]json.RawMessage
		}
	}
	if e = json.Unmarshal(b, &d); e != nil {
		t.Fatal(e)
	}
	for path, methods := range map[string][]string{"/v1/calendar/events": {"get", "post"}, "/v1/calendar/events/{id}": {"delete"}, "/v1/news/settings": {"get", "put"}, "/v1/news/headlines": {"post"}, "/v1/provider-settings": {"get"}, "/v1/provider-settings/{id}": {"put", "delete"}} {
		for _, method := range methods {
			op := d.Paths[path][method]
			if len(op.Security) != 1 || len(op.Security[0]) != 1 {
				t.Fatalf("%s %s: missing admin boundary", method, path)
			}
			if _, ok := op.Security[0]["bearerAuth"]; !ok || op.Responses["401"] == nil {
				t.Fatalf("%s %s: missing admin auth", method, path)
			}
		}
	}
	gate := d.Paths["/v1/news/headlines"]["post"].RequestBody.Content["application/json"].Schema
	if len(gate.Required) != 1 || gate.Required[0] != "execute" || len(gate.Properties["execute"].Enum) != 1 || string(gate.Properties["execute"].Enum[0]) != "true" {
		t.Fatal("external news must require execute=true")
	}
}
