package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tcc-dados-publicos/govdata/internal/db"
)

func newHTTPTestServer(t *testing.T) (*httptest.Server, *db.DB) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "govdata-test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	srv := New(database, "127.0.0.1:0")
	ts := httptest.NewServer(srv.mux)
	t.Cleanup(ts.Close)
	return ts, database
}

func getMap(t *testing.T, ts *httptest.Server, path string) map[string]any {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return result
}

func postMap(t *testing.T, ts *httptest.Server, path string, body any) map[string]any {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return result
}

func TestIndexSchemaStatusAndToolsEndpoints(t *testing.T) {
	ts, _ := newHTTPTestServer(t)

	if got := getMap(t, ts, "/")["name"]; got != "govdata-api" {
		t.Fatalf("unexpected API name: %v", got)
	}
	if fontes := getMap(t, ts, "/schema")["fontes"]; fontes == nil {
		t.Fatal("expected schema fontes")
	}
	if desc := getMap(t, ts, "/schema/bcb")["descricao"]; desc == nil {
		t.Fatal("expected BCB schema description")
	}
	if tables := getMap(t, ts, "/status")["tabelas"]; tables == nil {
		t.Fatal("expected status table counts")
	}
	if tools := getMap(t, ts, "/tools")["tools"]; tools == nil {
		t.Fatal("expected tools list")
	}
}

func TestQueryEndpointRejectsWrites(t *testing.T) {
	ts, _ := newHTTPTestServer(t)

	res := postMap(t, ts, "/query", map[string]any{"sql": "SELECT 1 AS n"})
	if count := res["count"].(float64); count != 1 {
		t.Fatalf("expected one row, got %v", count)
	}

	res = postMap(t, ts, "/query", map[string]any{"sql": "SELECT 1; DROP TABLE rfb_empresas"})
	if res["error"] == nil {
		t.Fatal("expected chained statement to be rejected")
	}
}

func TestSearchAndDataEndpointsUseLocalTables(t *testing.T) {
	ts, database := newHTTPTestServer(t)
	_, err := database.Exec(`
		INSERT INTO rfb_empresas (CNPJ_BASICO, RAZAO_SOCIAL, PORTE_EMPRESA)
		VALUES ('00000000', 'EMPRESA TESTE LTDA', '01');
		INSERT INTO rfb_estabelecimentos
			(CNPJ_BASICO, CNPJ_ORDEM, CNPJ_DV, NOME_FANTASIA, SITUACAO_CADASTRAL, DATA_INICIO_ATIVIDADE, CNAE_FISCAL_PRINCIPAL, UF)
		VALUES ('00000000', '0001', '00', 'TESTE', '02', '20260101', '6201501', 'SP');
	`)
	if err != nil {
		t.Fatalf("seed data: %v", err)
	}

	search := getMap(t, ts, "/search?q=TESTE&source=rfb")
	if count := search["count"].(float64); count == 0 {
		t.Fatalf("expected search results: %+v", search)
	}

	data := getMap(t, ts, "/data/rfb/00000000")
	if count := data["count"].(float64); count != 1 {
		t.Fatalf("expected one RFB data row, got %v", count)
	}
}

func TestFetchEndpointReportsRFBImporterGuidance(t *testing.T) {
	ts, _ := newHTTPTestServer(t)
	res := postMap(t, ts, "/fetch", map[string]any{"source": "rfb"})
	logID, ok := res["log_id"].(float64)
	if !ok || logID == 0 {
		t.Fatalf("expected fetch log id: %+v", res)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status := getMap(t, ts, "/status")
		logs, _ := status["coleta_recente"].([]any)
		if len(logs) == 0 {
			continue
		}
		entry, _ := logs[0].(map[string]any)
		if entry["status"] == "aviso" && strings.Contains(entry["mensagem"].(string), "rfb_cnpj_fetch") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("expected RFB fetch guidance in collection log")
}
