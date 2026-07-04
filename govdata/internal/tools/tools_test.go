package tools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAllToolsHasExpectedDefinitions(t *testing.T) {
	defs := AllTools()
	if len(defs) != 8 {
		t.Fatalf("expected 8 tools, got %d", len(defs))
	}

	seen := map[string]bool{}
	for _, def := range defs {
		if def.Type != "function" {
			t.Fatalf("unexpected tool type for %s: %s", def.Function.Name, def.Type)
		}
		if def.Function.Name == "" || def.Function.Description == "" {
			t.Fatalf("tool definition missing name or description: %+v", def)
		}
		if seen[def.Function.Name] {
			t.Fatalf("duplicate tool name: %s", def.Function.Name)
		}
		seen[def.Function.Name] = true
	}
}

func TestExecuteValidatesRequiredArguments(t *testing.T) {
	executor := NewExecutor("http://example.invalid")

	for name, args := range map[string]map[string]any{
		"search_data":            {},
		"get_series":             {"source": "bcb"},
		"query_db":               {},
		"fetch_data":             {},
		"get_company":            {},
		"get_economic_indicator": {},
		"list_localities":        {},
	} {
		if _, err := executor.Execute(name, args); err == nil {
			t.Fatalf("expected validation error for %s", name)
		}
	}

	if _, err := executor.Execute("missing_tool", map[string]any{}); err == nil {
		t.Fatal("expected unknown tool error")
	}
}

func TestExecutorCallsHTTPAPI(t *testing.T) {
	var seen []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.String())
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer ts.Close()

	executor := NewExecutor(ts.URL + "/")
	calls := []struct {
		name string
		args map[string]any
		want string
	}{
		{"search_data", map[string]any{"query": "IPCA", "source": "bcb", "limit": 3}, "GET /search?"},
		{"get_series", map[string]any{"source": "bcb", "series_id": "433"}, "GET /data/bcb/433"},
		{"query_db", map[string]any{"sql": "SELECT 1"}, "POST /query"},
		{"fetch_data", map[string]any{"source": "ibge"}, "POST /fetch"},
		{"get_schema", map[string]any{"source": "rfb"}, "GET /schema/rfb"},
		{"list_localities", map[string]any{"level": "UF"}, "POST /query"},
	}

	for _, call := range calls {
		if _, err := executor.Execute(call.name, call.args); err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
		if got := seen[len(seen)-1]; !strings.HasPrefix(got, call.want) {
			t.Fatalf("%s: expected prefix %q, got %q", call.name, call.want, got)
		}
	}
}

func TestJSONRows(t *testing.T) {
	if got := jsonRows(`{"rows":[{"n":1}]}`); got != `[{"n":1}]` {
		t.Fatalf("unexpected rows: %s", got)
	}
	if got := jsonRows(`not-json`); got != "[]" {
		t.Fatalf("unexpected fallback for invalid JSON: %s", got)
	}
}
