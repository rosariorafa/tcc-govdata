//go:build integration
// +build integration

// Testes de integração da govdata API.
//
// Execução rápida (sem fontes externas — apenas RFB local):
//
//	go test -v -tags integration -run TestRFB ./govdata/internal/api/
//
// Execução completa (requer acesso à internet):
//
//	go test -v -tags integration -timeout 10m ./govdata/internal/api/
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"tcc-dados-publicos/govdata/internal/collectors"
	"tcc-dados-publicos/govdata/internal/db"
)

// ─── helpers ──────────────────────────────────────────────────────────────────

// newTestServer cria um Server com banco em memória e retorna o httptest.Server.
func newTestServer(t *testing.T) (*httptest.Server, *db.DB) {
	t.Helper()
	tmp := t.TempDir()
	database, err := db.Open(filepath.Join(tmp, "govdata_test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	srv := New(database, "127.0.0.1:0")
	ts := httptest.NewServer(srv.mux)
	t.Cleanup(ts.Close)
	return ts, database
}

// postJSON faz POST JSON e retorna o body decodificado como map.
func postJSON(t *testing.T, ts *httptest.Server, path string, body any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var result map[string]any
	json.Unmarshal(raw, &result)
	return result
}

// getJSON faz GET e retorna o body decodificado como map.
func getJSON(t *testing.T, ts *httptest.Server, path string) map[string]any {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var result map[string]any
	json.Unmarshal(raw, &result)
	return result
}

// waitFetch aguarda até que o log de coleta com o ID exato atinja "concluido" ou "erro".
// Consulta diretamente a coleta_log via POST /query.
func waitFetch(t *testing.T, ts *httptest.Server, logID float64, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(400 * time.Millisecond)
		res := postJSON(t, ts, "/query", map[string]any{
			"sql": fmt.Sprintf("SELECT status, mensagem FROM coleta_log WHERE id = %.0f", logID),
		})
		rows, _ := res["rows"].([]any)
		if len(rows) == 0 {
			continue
		}
		row, _ := rows[0].(map[string]any)
		status, _ := row["status"].(string)
		if status == "concluido" || status == "erro" {
			msg, _ := row["mensagem"].(string)
			return status + ": " + msg
		}
	}
	t.Errorf("timeout aguardando fetch logID=%.0f", logID)
	return "timeout"
}

// testdataDir retorna o caminho absoluto para govdata/testdata.
func testdataDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller falhou")
	}
	// file = .../govdata/internal/api/api_integration_test.go
	// sobe 3 níveis: api → internal → govdata
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata")
}

// tableCount consulta COUNT(*) de uma tabela via POST /query.
func tableCount(t *testing.T, ts *httptest.Server, table string) int64 {
	t.Helper()
	res := postJSON(t, ts, "/query", map[string]any{
		"sql": "SELECT COUNT(*) AS n FROM " + table,
	})
	rows, _ := res["rows"].([]any)
	if len(rows) == 0 {
		return 0
	}
	row, _ := rows[0].(map[string]any)
	switch v := row["n"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func importRFBFixture(t *testing.T, database *db.DB, file, fileType string) {
	t.Helper()
	absPath := filepath.Join(testdataDir(t), "rfb", file)
	if _, err := os.Stat(absPath); err != nil {
		t.Skipf("fixture ausente: %s", absPath)
	}
	if _, err := collectors.ImportRFBFile(context.Background(), database.DB, absPath, fileType); err != nil {
		t.Fatalf("importar fixture rfb/%s: %v", fileType, err)
	}
}

// ─── GET / e /schema ─────────────────────────────────────────────────────────

func TestIndex(t *testing.T) {
	ts, _ := newTestServer(t)
	res := getJSON(t, ts, "/")
	if res["name"] != "govdata-api" {
		t.Errorf("esperado name=govdata-api, got %v", res["name"])
	}
}

func TestSchema(t *testing.T) {
	ts, _ := newTestServer(t)
	res := getJSON(t, ts, "/schema")
	fontes, _ := res["fontes"].(map[string]any)
	for _, src := range []string{"bcb", "ibge", "ipea", "rfb"} {
		if _, ok := fontes[src]; !ok {
			t.Errorf("fonte '%s' ausente no schema", src)
		}
	}
}

func TestSchemaSource(t *testing.T) {
	ts, _ := newTestServer(t)
	for _, src := range []string{"bcb", "ibge", "ipea", "rfb"} {
		res := getJSON(t, ts, "/schema/"+src)
		if res["descricao"] == nil {
			t.Errorf("schema/%s sem campo descricao", src)
		}
	}
	res := getJSON(t, ts, "/schema/inexistente")
	if res["error"] == nil {
		t.Error("esperado erro para fonte inexistente")
	}
}

// ─── POST /query ─────────────────────────────────────────────────────────────

func TestQuery(t *testing.T) {
	ts, _ := newTestServer(t)

	// Query válida
	res := postJSON(t, ts, "/query", map[string]any{"sql": "SELECT 1+1 AS soma"})
	rows, _ := res["rows"].([]any)
	if len(rows) == 0 {
		t.Fatal("query SELECT 1+1 não retornou linha")
	}

	// Query DDL deve ser bloqueada
	res = postJSON(t, ts, "/query", map[string]any{"sql": "DROP TABLE rfb_empresas"})
	if res["error"] == nil {
		t.Error("DDL deveria retornar erro")
	}

	// Body inválido
	resp, _ := http.Post(ts.URL+"/query", "application/json", strings.NewReader("not json"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("esperado 400, got %d", resp.StatusCode)
	}
}

// ─── GET /status ─────────────────────────────────────────────────────────────

func TestStatus(t *testing.T) {
	ts, _ := newTestServer(t)
	res := getJSON(t, ts, "/status")
	if res["tabelas"] == nil {
		t.Error("campo tabelas ausente")
	}
	if res["timestamp"] == nil {
		t.Error("campo timestamp ausente")
	}
}

// ─── RFB: carga inicial com fixtures locais ───────────────────────────────────

// TestRFBInitialLoad testa a carga de todos os tipos RFB usando fixtures locais.
// Não requer internet — usa os CSVs em govdata/testdata/rfb/.
func TestRFBInitialLoad(t *testing.T) {
	ts, database := newTestServer(t)

	type rfbCase struct {
		file     string
		fileType string
		table    string
		wantMin  int64
	}

	cases := []rfbCase{
		{"Empresas0.csv", "empresas", "rfb_empresas", 2},
		{"Estabelecimentos0.csv", "estabelecimentos", "rfb_estabelecimentos", 2},
		{"Socios0.csv", "socios", "rfb_socios", 2},
		{"Cnaes.csv", "cnaes", "rfb_cnaes", 2},
		{"Municipios.csv", "municipios", "rfb_municipios", 2},
		{"Naturezas.csv", "naturezas", "rfb_naturezas", 2},
		{"Qualificacoes.csv", "qualificacoes", "rfb_qualificacoes", 2},
		{"Motivos.csv", "motivos", "rfb_motivos", 2},
		{"Paises.csv", "paises", "rfb_paises", 2},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.fileType, func(t *testing.T) {
			importRFBFixture(t, database, tc.file, tc.fileType)

			n := tableCount(t, ts, tc.table)
			if n < tc.wantMin {
				t.Errorf("%s: esperado >= %d linhas, got %d", tc.table, tc.wantMin, n)
			}
			t.Logf("%s: %d linhas", tc.table, n)
		})
	}
}

// TestRFBSearch verifica o endpoint /search para dados RFB já carregados.
func TestRFBSearch(t *testing.T) {
	ts, database := newTestServer(t)
	importRFBFixture(t, database, "Empresas0.csv", "empresas")

	resp, err := http.Get(ts.URL + "/search?q=TESTE&source=rfb")
	if err != nil {
		t.Fatalf("GET /search: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var sr map[string]any
	json.Unmarshal(raw, &sr)

	count, _ := sr["count"].(float64)
	if count == 0 {
		t.Errorf("busca por 'TESTE' deveria retornar resultados; resposta: %s", raw)
	}
	t.Logf("search 'TESTE' rfb: %.0f resultado(s)", count)
}

// TestRFBGetData verifica o endpoint /data/rfb/{cnpj_basico}.
func TestRFBGetData(t *testing.T) {
	ts, database := newTestServer(t)
	importRFBFixture(t, database, "Empresas0.csv", "empresas")
	importRFBFixture(t, database, "Estabelecimentos0.csv", "estabelecimentos")

	res := getJSON(t, ts, "/data/rfb/00000000")
	rows, _ := res["data"].([]any)
	if len(rows) == 0 {
		t.Error("GET /data/rfb/00000000 deveria retornar estabelecimento")
	}
	t.Logf("data rfb/00000000: %d estabelecimento(s)", len(rows))
}

// logOrSkipExternalErr verifica o status e loga aviso (em vez de falhar) para erros de API externa.
func logOrSkipExternalErr(t *testing.T, label, status string) bool {
	t.Helper()
	if strings.Contains(status, "HTTP 5") || strings.Contains(status, "timeout") {
		t.Logf("AVISO: %s — API externa instável: %s", label, status)
		return true
	}
	if strings.HasPrefix(status, "erro") {
		t.Errorf("%s falhou: %s", label, status)
	}
	return false
}

// TestBCBInitialLoad carrega 3 séries clássicas do BCB SGS e valida persistência.
func TestBCBInitialLoad(t *testing.T) {
	ts, _ := newTestServer(t)

	series := []struct {
		id   string
		nome string
	}{
		{"433", "IPCA mensal"},
		{"4189", "Selic diária (meta)"},
		{"11426", "PIB nominal mensal"},
	}

	for _, s := range series {
		s := s
		t.Run(s.nome, func(t *testing.T) {
			res := postJSON(t, ts, "/fetch", map[string]any{
				"source":    "bcb",
				"series_id": s.id,
			})
			logID, _ := res["log_id"].(float64)
			t.Logf("fetch aceito, log_id=%.0f", logID)

			status := waitFetch(t, ts, logID, 90*time.Second)
			if logOrSkipExternalErr(t, "BCB/"+s.id, status) {
				return
			}

			n := tableCount(t, ts, "bcb_valores")
			t.Logf("bcb_valores após série %s: %d linhas totais", s.id, n)
			if n == 0 {
				t.Errorf("bcb_valores vazia após fetch série %s", s.id)
			}

			// Verifica /data endpoint
			dataRes := getJSON(t, ts, "/data/bcb/"+s.id)
			rows, _ := dataRes["data"].([]any)
			if len(rows) == 0 {
				t.Errorf("GET /data/bcb/%s não retornou valores", s.id)
			}
			t.Logf("GET /data/bcb/%s: %d valores", s.id, len(rows))
		})
	}

	// Busca
	res := getJSON(t, ts, "/search?q=IPCA&source=bcb")
	t.Logf("search 'IPCA' bcb: count=%.0f", res["count"])
}

// ─── IPEA: carga inicial (requer internet) ────────────────────────────────────

// TestIPEAInitialLoad coleta metadados do IPEA e uma série de valores.
func TestIPEAInitialLoad(t *testing.T) {
	ts, _ := newTestServer(t)

	// 1. Coleta metadados (todos os temas + séries)
	t.Run("metadados", func(t *testing.T) {
		res := postJSON(t, ts, "/fetch", map[string]any{"source": "ipea"})
		logID, _ := res["log_id"].(float64)
		status := waitFetch(t, ts, logID, 5*time.Minute)
		if strings.Contains(status, "HTTP 5") {
			t.Skipf("IPEA API instável (erro externo): %s", status)
		}
		if strings.HasPrefix(status, "erro") {
			t.Fatalf("IPEA metadados: %s", status)
		}

		nSeries := tableCount(t, ts, "ipea_series")
		nTemas := tableCount(t, ts, "ipea_temas")
		t.Logf("ipea_series=%d  ipea_temas=%d", nSeries, nTemas)
		if nSeries == 0 {
			t.Error("ipea_series vazia após carga de metadados")
		}
		if nTemas == 0 {
			t.Error("ipea_temas vazia após carga")
		}
	})

	// 2. Coleta valores de série conhecida: IPCA acumulado 12 meses
	t.Run("valores_PRECOS12_IPCAG", func(t *testing.T) {
		res := postJSON(t, ts, "/fetch", map[string]any{
			"source":    "ipea",
			"series_id": "PRECOS12_IPCAG12",
		})
		logID, _ := res["log_id"].(float64)
		status := waitFetch(t, ts, logID, 90*time.Second)
		if logOrSkipExternalErr(t, "IPEA/PRECOS12_IPCAG12", status) {
			return
		}

		n := tableCount(t, ts, "ipea_valores")
		t.Logf("ipea_valores após série PRECOS12_IPCAG12: %d", n)

		dataRes := getJSON(t, ts, "/data/ipea/PRECOS12_IPCAG12")
		rows, _ := dataRes["data"].([]any)
		t.Logf("GET /data/ipea/PRECOS12_IPCAG12: %d valores", len(rows))
	})

	// 3. Busca
	res := getJSON(t, ts, "/search?q=IPCA&source=ipea")
	t.Logf("search 'IPCA' ipea: count=%.0f", res["count"])
}

// ─── IBGE: carga inicial (requer internet) ────────────────────────────────────

// TestIBGEInitialLoad coleta estados e municípios do IBGE.
func TestIBGEInitialLoad(t *testing.T) {
	ts, _ := newTestServer(t)

	res := postJSON(t, ts, "/fetch", map[string]any{"source": "ibge"})
	logID, _ := res["log_id"].(float64)
	t.Logf("fetch aceito, log_id=%.0f", logID)

	status := waitFetch(t, ts, logID, 3*time.Minute)
	if logOrSkipExternalErr(t, "IBGE", status) {
		return
	}

	nLoc := tableCount(t, ts, "ibge_localidades")
	t.Logf("ibge_localidades: %d linhas", nLoc)
	if nLoc < 27 {
		t.Errorf("ibge_localidades deveria ter >= 27 estados, got %d", nLoc)
	}

	// Busca SP
	res2 := getJSON(t, ts, "/search?q=São Paulo&source=ibge")
	t.Logf("search 'São Paulo' ibge: count=%.0f", res2["count"])
}

// ─── Carga completa — todas as fontes ────────────────────────────────────────

// TestFullInitialLoad executa a carga de todas as fontes em sequência.
// Serve como smoke-test de integração completo.
func TestFullInitialLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("TestFullInitialLoad ignorado com -short")
	}

	ts, database := newTestServer(t)

	t.Log("=== 1/4 BCB ===")
	for _, serie := range []string{"433", "4189"} {
		res := postJSON(t, ts, "/fetch", map[string]any{"source": "bcb", "series_id": serie})
		logID, _ := res["log_id"].(float64)
		waitFetch(t, ts, logID, 90*time.Second)
	}
	t.Logf("bcb_series=%d  bcb_valores=%d",
		tableCount(t, ts, "bcb_series"), tableCount(t, ts, "bcb_valores"))

	t.Log("=== 2/4 IBGE ===")
	{
		res := postJSON(t, ts, "/fetch", map[string]any{"source": "ibge"})
		logID, _ := res["log_id"].(float64)
		waitFetch(t, ts, logID, 3*time.Minute)
	}
	t.Logf("ibge_localidades=%d", tableCount(t, ts, "ibge_localidades"))

	t.Log("=== 3/4 IPEA metadados ===")
	{
		res := postJSON(t, ts, "/fetch", map[string]any{"source": "ipea"})
		logID, _ := res["log_id"].(float64)
		waitFetch(t, ts, logID, 5*time.Minute)
	}
	t.Logf("ipea_series=%d  ipea_temas=%d",
		tableCount(t, ts, "ipea_series"), tableCount(t, ts, "ipea_temas"))

	t.Log("=== 4/4 RFB (fixtures locais) ===")
	rfbFiles := []struct{ file, ft string }{
		{"Empresas0.csv", "empresas"},
		{"Estabelecimentos0.csv", "estabelecimentos"},
		{"Socios0.csv", "socios"},
		{"Cnaes.csv", "cnaes"},
		{"Municipios.csv", "municipios"},
		{"Naturezas.csv", "naturezas"},
		{"Qualificacoes.csv", "qualificacoes"},
		{"Motivos.csv", "motivos"},
		{"Paises.csv", "paises"},
	}
	for _, f := range rfbFiles {
		importRFBFixture(t, database, f.file, f.ft)
	}
	t.Logf("rfb_empresas=%d  rfb_estabelecimentos=%d  rfb_socios=%d",
		tableCount(t, ts, "rfb_empresas"),
		tableCount(t, ts, "rfb_estabelecimentos"),
		tableCount(t, ts, "rfb_socios"))

	t.Log("=== GET /status final ===")
	st := getJSON(t, ts, "/status")
	tables, _ := st["tabelas"].(map[string]any)
	for tbl, cnt := range tables {
		t.Logf("  %-35s %v", tbl, cnt)
	}
}
