// Package api implementa o servidor HTTP da govdata API.
package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"tcc-dados-publicos/govdata/internal/db"
)

// Server encapsula o servidor HTTP e o banco de dados.
type Server struct {
	db   *db.DB
	mux  *http.ServeMux
	addr string
}

// New cria um novo servidor HTTP.
func New(database *db.DB, addr string) *Server {
	s := &Server{db: database, mux: http.NewServeMux(), addr: addr}
	s.registerRoutes()
	return s
}

// ListenAndServe inicia o servidor.
func (s *Server) ListenAndServe() error {
	log.Printf("[api] servidor iniciado em http://%s", s.addr)
	return http.ListenAndServe(s.addr, s.mux)
}

// registerRoutes registra todos os endpoints.
func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /", s.handleIndex)
	s.mux.HandleFunc("GET /schema", s.handleSchema)
	s.mux.HandleFunc("GET /schema/{source}", s.handleSchemaSource)
	s.mux.HandleFunc("POST /query", s.handleQuery)
	s.mux.HandleFunc("GET /search", s.handleSearch)
	s.mux.HandleFunc("GET /data/{source}/{series_id}", s.handleGetData)
	s.mux.HandleFunc("POST /fetch", s.handleFetch)
	s.mux.HandleFunc("GET /status", s.handleStatus)
	s.registerToolsRoutes()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":      "govdata-api",
		"version":   "0.1.0",
		"descricao": "API local para dados públicos brasileiros com suporte a agentes de IA",
		"endpoints": []string{
			"GET  /schema                     - lista todas as fontes e tabelas",
			"GET  /schema/{source}            - schema detalhado de uma fonte (bcb|ibge|ipea|rfb)",
			"POST /query                      - executa SQL read-only { \"sql\": \"SELECT ...\" }",
			"GET  /search?q=&source=&limit=   - busca séries/dados por termo",
			"GET  /data/{source}/{series_id}  - valores de uma série específica",
			"POST /fetch                      - dispara coleta de dados { \"source\": \"bcb\", \"series_id\": \"1\" }",
			"GET  /status                     - status do banco de dados",
			"GET  /tools                      - lista todas as agent tools (OpenAI function-calling format)",
			"POST /tools/call                 - executa uma tool { \"name\": \"search_data\", \"arguments\": {...} }",
		},
	})
}

var schemaInfo = map[string]any{
	"bcb": map[string]any{
		"descricao": "Banco Central do Brasil — Sistema Gerenciador de Séries Temporais (SGS)",
		"tipo":      "API on-demand REST",
		"tabelas": []map[string]any{
			{"nome": "bcb_series", "descricao": "Metadados das séries", "campos": []string{"codigo", "nome", "unidade", "frequencia", "fonte", "coletado_em"}},
			{"nome": "bcb_valores", "descricao": "Valores por data", "campos": []string{"serie_codigo", "data", "valor"}},
		},
	},
	"ibge": map[string]any{
		"descricao": "IBGE — SIDRA (Agregados) e Localidades",
		"tipo":      "API on-demand REST",
		"tabelas": []map[string]any{
			{"nome": "ibge_agregados", "descricao": "Tabelas do SIDRA", "campos": []string{"id", "nome", "url", "coletado_em"}},
			{"nome": "ibge_localidades", "descricao": "Estados e municípios", "campos": []string{"id", "nome", "sigla", "nivel", "regiao_id", "regiao_nome", "coletado_em"}},
		},
	},
	"ipea": map[string]any{
		"descricao": "IPEA — Ipeadata (OData v4)",
		"tipo":      "API on-demand OData 4.0",
		"tabelas": []map[string]any{
			{"nome": "ipea_series", "descricao": "Metadados das séries", "campos": []string{"SERCODIGO", "SERNOME", "BASNOME", "FNTSIGLA", "PERNOME", "UNINOME", "MULNOME", "SERSTATUS", "TEMCODIGO", "PAICODIGO", "SERNUMERICA", "SERATUALIZACAO", "coletado_em"}},
			{"nome": "ipea_valores", "descricao": "Valores das séries", "campos": []string{"SERCODIGO", "TERCODIGO", "VALDATA", "VALVALOR"}},
			{"nome": "ipea_temas", "descricao": "Temas temáticos", "campos": []string{"TEMCODIGO", "TEMNOME", "TEMCODPAI", "coletado_em"}},
		},
	},
	"rfb": map[string]any{
		"descricao": "Receita Federal — CNPJ (bulk download, partições ZIP/CSV)",
		"tipo":      "Extração pontual (bulk)",
		"tabelas": []map[string]any{
			{"nome": "rfb_empresas", "descricao": "Cadastro de empresas", "campos": []string{"CNPJ_BASICO", "RAZAO_SOCIAL", "NATUREZA_JURIDICA", "QUALIFICACAO_RESPONSAVEL", "CAPITAL_SOCIAL", "PORTE_EMPRESA", "ENTE_FED_RESPONSAVEL"}},
			{"nome": "rfb_estabelecimentos", "descricao": "Estabelecimentos e filiais (29 campos)", "campos": []string{"CNPJ_BASICO", "CNPJ_ORDEM", "CNPJ_DV", "IDENTIFICADOR_MATRIZ_FILIAL", "NOME_FANTASIA", "SITUACAO_CADASTRAL", "DATA_SITUACAO_CADASTRAL", "MOTIVO_SITUACAO_CADASTRAL", "NOME_CIDADE_EXTERIOR", "PAIS", "DATA_INICIO_ATIVIDADE", "CNAE_FISCAL_PRINCIPAL", "CNAE_FISCAL_SECUNDARIA", "TIPO_LOGRADOURO", "LOGRADOURO", "NUMERO", "COMPLEMENTO", "BAIRRO", "CEP", "UF", "MUNICIPIO", "DDD_1", "TELEFONE_1", "DDD_2", "TELEFONE_2", "DDD_FAX", "FAX", "CORREIO_ELETRONICO", "SITUACAO_ESPECIAL"}},
			{"nome": "rfb_socios", "descricao": "Quadro societário", "campos": []string{"CNPJ_BASICO", "IDENTIFICADOR_SOCIO", "NOME_SOCIO_RAZAO_SOCIAL", "CNPJ_CPF_SOCIO", "QUALIFICACAO_SOCIO", "DATA_ENTRADA_SOCIEDADE", "PAIS", "REPRESENTANTE_LEGAL", "NOME_REPRESENTANTE", "QUALIF_REPRESENTANTE_LEGAL", "FAIXA_ETARIA"}},
			{"nome": "rfb_cnaes", "descricao": "Atividades econômicas (CNAE)", "campos": []string{"CODIGO", "DESCRICAO"}},
			{"nome": "rfb_municipios", "descricao": "Municípios", "campos": []string{"CODIGO", "DESCRICAO"}},
			{"nome": "rfb_naturezas", "descricao": "Naturezas jurídicas", "campos": []string{"CODIGO", "DESCRICAO"}},
			{"nome": "rfb_qualificacoes", "descricao": "Qualificações de sócios", "campos": []string{"CODIGO", "DESCRICAO"}},
			{"nome": "rfb_motivos", "descricao": "Motivos de situação cadastral", "campos": []string{"CODIGO", "DESCRICAO"}},
			{"nome": "rfb_paises", "descricao": "Países", "campos": []string{"CODIGO", "DESCRICAO"}},
		},
	},
}

func (s *Server) handleSchema(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"fontes": schemaInfo,
	})
}

func (s *Server) handleSchemaSource(w http.ResponseWriter, r *http.Request) {
	source := strings.ToLower(r.PathValue("source"))
	info, ok := schemaInfo[source]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("fonte desconhecida: %s (use bcb|ibge|ipea|rfb)", source))
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleQuery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SQL   string `json:"sql"`
		Limit int    `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "body JSON inválido: "+err.Error())
		return
	}
	if body.SQL == "" {
		writeError(w, http.StatusBadRequest, "campo 'sql' é obrigatório")
		return
	}
	if body.Limit <= 0 || body.Limit > 10000 {
		body.Limit = 1000
	}

	rows, err := s.db.QueryReadOnly(body.SQL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "erro na query: "+err.Error())
		return
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	results := make([]map[string]any, 0)
	count := 0
	for rows.Next() && count < body.Limit {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			writeError(w, http.StatusInternalServerError, "scan: "+err.Error())
			return
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			row[col] = vals[i]
		}
		results = append(results, row)
		count++
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"rows":  results,
		"count": len(results),
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	source := strings.ToLower(r.URL.Query().Get("source"))
	limitStr := r.URL.Query().Get("limit")
	limit := 20
	if limitStr != "" {
		fmt.Sscanf(limitStr, "%d", &limit)
	}
	if limit <= 0 || limit > 500 {
		limit = 20
	}
	if q == "" {
		writeError(w, http.StatusBadRequest, "parâmetro 'q' é obrigatório")
		return
	}

	pattern := "%" + q + "%"
	type result struct {
		Fonte  string `json:"fonte"`
		Tabela string `json:"tabela"`
		Codigo string `json:"codigo"`
		Nome   string `json:"nome"`
		Extra  string `json:"extra,omitempty"`
	}
	var results []result

	search := func(fonte, query string, args ...any) {
		rows, err := s.db.Query(query, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var r result
			r.Fonte = fonte
			rows.Scan(&r.Tabela, &r.Codigo, &r.Nome, &r.Extra)
			results = append(results, r)
		}
	}

	if source == "" || source == "bcb" {
		search("bcb",
			`SELECT 'bcb_series', codigo, nome, unidade FROM bcb_series WHERE nome LIKE ? LIMIT ?`,
			pattern, limit)
	}
	if source == "" || source == "ipea" {
		search("ipea",
			`SELECT 'ipea_series', SERCODIGO, SERNOME, UNINOME FROM ipea_series WHERE SERNOME LIKE ? LIMIT ?`,
			pattern, limit)
	}
	if source == "" || source == "rfb" {
		search("rfb",
			`SELECT 'rfb_empresas', CNPJ_BASICO, RAZAO_SOCIAL, PORTE_EMPRESA FROM rfb_empresas WHERE RAZAO_SOCIAL LIKE ? LIMIT ?`,
			pattern, limit)
		search("rfb",
			`SELECT 'rfb_cnaes', CODIGO, DESCRICAO, '' FROM rfb_cnaes WHERE DESCRICAO LIKE ? LIMIT ?`,
			pattern, limit)
	}
	if source == "" || source == "ibge" {
		search("ibge",
			`SELECT 'ibge_localidades', CAST(id AS TEXT), nome, sigla FROM ibge_localidades WHERE nome LIKE ? LIMIT ?`,
			pattern, limit)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"query":   q,
		"results": results,
		"count":   len(results),
	})
}

func (s *Server) handleGetData(w http.ResponseWriter, r *http.Request) {
	source := strings.ToLower(r.PathValue("source"))
	seriesID := r.PathValue("series_id")
	startDate := r.URL.Query().Get("start_date")
	endDate := r.URL.Query().Get("end_date")

	var query string
	var args []any

	switch source {
	case "bcb":
		query = `SELECT data, valor FROM bcb_valores WHERE serie_codigo = ?`
		args = append(args, seriesID)
		if startDate != "" {
			query += ` AND data >= ?`
			args = append(args, startDate)
		}
		if endDate != "" {
			query += ` AND data <= ?`
			args = append(args, endDate)
		}
		query += ` ORDER BY data`

	case "ipea":
		query = `SELECT VALDATA, VALVALOR, TERCODIGO FROM ipea_valores WHERE SERCODIGO = ?`
		args = append(args, seriesID)
		if startDate != "" {
			query += ` AND VALDATA >= ?`
			args = append(args, startDate)
		}
		if endDate != "" {
			query += ` AND VALDATA <= ?`
			args = append(args, endDate)
		}
		query += ` ORDER BY VALDATA`

	case "rfb":
		query = `SELECT e.CNPJ_BASICO, e.CNPJ_ORDEM, e.CNPJ_DV, e.NOME_FANTASIA,
		              e.SITUACAO_CADASTRAL, e.DATA_INICIO_ATIVIDADE, e.CNAE_FISCAL_PRINCIPAL, e.UF
		         FROM rfb_estabelecimentos e
		         WHERE e.CNPJ_BASICO = ?`
		args = append(args, seriesID)

	default:
		writeError(w, http.StatusBadRequest, "fonte inválida: use bcb|ipea|rfb")
		return
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "erro na consulta: "+err.Error())
		return
	}
	defer rows.Close()

	cols, _ := rows.Columns()
	var results []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		rows.Scan(ptrs...)
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			row[col] = vals[i]
		}
		results = append(results, row)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"fonte":     source,
		"series_id": seriesID,
		"data":      results,
		"count":     len(results),
	})
}

func (s *Server) handleFetch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source    string `json:"source"`
		SeriesID  string `json:"series_id"`
		StartDate string `json:"start_date"`
		EndDate   string `json:"end_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "body inválido: "+err.Error())
		return
	}
	if body.Source == "" {
		writeError(w, http.StatusBadRequest, "'source' é obrigatório")
		return
	}

	logID := s.logColeta(body.Source, body.SeriesID, "iniciado", "")

	go func() {
		var err error
		switch strings.ToLower(body.Source) {
		case "bcb":
			if body.SeriesID == "" {
				s.updateColeta(logID, "erro", "series_id obrigatório para BCB")
				return
			}
			var codigo int
			fmt.Sscanf(body.SeriesID, "%d", &codigo)
			err = fetchBCBBackground(s.db.DB, codigo)
		case "ipea":
			if body.SeriesID != "" {
				err = fetchIPEABackground(s.db.DB, body.SeriesID)
			} else {
				err = fetchIPEAAllBackground(s.db.DB)
			}
		case "ibge":
			err = fetchIBGEBackground(s.db.DB)
		case "rfb":
			s.updateColeta(logID, "aviso", "RFB: use o rfb_cnpj_fetch para importar arquivos bulk")
			return
		default:
			s.updateColeta(logID, "erro", "fonte desconhecida: "+body.Source)
			return
		}
		if err != nil {
			s.updateColeta(logID, "erro", err.Error())
		} else {
			s.updateColeta(logID, "concluido", "")
		}
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":   "aceito",
		"log_id":   logID,
		"mensagem": fmt.Sprintf("coleta de '%s' iniciada em background; consulte GET /status para acompanhar", body.Source),
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	counts := map[string]int64{}
	tables := []string{
		"bcb_series", "bcb_valores",
		"ibge_agregados", "ibge_localidades",
		"ipea_series", "ipea_valores", "ipea_temas",
		"rfb_empresas", "rfb_estabelecimentos", "rfb_socios",
		"rfb_cnaes", "rfb_municipios", "rfb_naturezas",
	}
	for _, t := range tables {
		var n int64
		s.db.QueryRow("SELECT COUNT(*) FROM " + t).Scan(&n)
		counts[t] = n
	}

	rows, _ := s.db.Query(
		`SELECT fonte,recurso,status,mensagem,iniciado_em,concluido_em
		 FROM coleta_log ORDER BY id DESC LIMIT 20`)
	type logEntry struct {
		Fonte       string `json:"fonte"`
		Recurso     string `json:"recurso"`
		Status      string `json:"status"`
		Mensagem    string `json:"mensagem"`
		IniciadoEm  string `json:"iniciado_em"`
		ConcluídoEm string `json:"concluido_em"`
	}
	var logs []logEntry
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var e logEntry
			var recurso, msg, concluido sql.NullString
			rows.Scan(&e.Fonte, &recurso, &e.Status, &msg, &e.IniciadoEm, &concluido)
			e.Recurso = recurso.String
			e.Mensagem = msg.String
			e.ConcluídoEm = concluido.String
			logs = append(logs, e)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tabelas":        counts,
		"coleta_recente": logs,
		"timestamp":      time.Now().Format(time.RFC3339),
	})
}

func (s *Server) logColeta(fonte, recurso, status, msg string) int64 {
	res, err := s.db.Exec(
		`INSERT INTO coleta_log (fonte,recurso,status,mensagem,iniciado_em) VALUES (?,?,?,?,?)`,
		fonte, recurso, status, msg, time.Now().Format(time.RFC3339))
	if err != nil {
		return 0
	}
	id, _ := res.LastInsertId()
	return id
}

func (s *Server) updateColeta(id int64, status, msg string) {
	s.db.Exec(
		`UPDATE coleta_log SET status=?, mensagem=?, concluido_em=? WHERE id=?`,
		status, msg, time.Now().Format(time.RFC3339), id)
}

func fetchBCBBackground(db *sql.DB, codigo int) error {
	return callBCBFetch(db, codigo)
}

func fetchIPEABackground(db *sql.DB, ser string) error {
	return callIPEAValores(db, ser)
}

func fetchIPEAAllBackground(db *sql.DB) error {
	return callIPEAMetadados(db)
}

func fetchIBGEBackground(db *sql.DB) error {
	return callIBGELocalidades(db)
}
