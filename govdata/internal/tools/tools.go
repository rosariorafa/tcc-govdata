// Package tools implementa as ferramentas de agente de IA para a govdata API.
// Expõe as capacidades da API como tools compatíveis com OpenAI function-calling
// e com o Model Context Protocol (MCP) sobre stdio JSON-RPC 2.0.
package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ToolDefinition descreve uma ferramenta para agentes de IA.
type ToolDefinition struct {
	Type     string       `json:"type"`
	Function FunctionSpec `json:"function"`
}

// FunctionSpec contém a especificação de uma função/tool.
type FunctionSpec struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Parameters  ParameterSpec `json:"parameters"`
}

// ParameterSpec descreve os parâmetros de uma função.
type ParameterSpec struct {
	Type       string                  `json:"type"`
	Properties map[string]PropertySpec `json:"properties"`
	Required   []string                `json:"required,omitempty"`
}

// PropertySpec descreve uma propriedade de parâmetro.
type PropertySpec struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

// AllTools retorna todas as definições de tools disponíveis.
func AllTools() []ToolDefinition {
	return []ToolDefinition{
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "search_data",
				Description: "Busca séries temporais, indicadores econômicos, empresas ou localidades por termo de texto em todas as fontes de dados públicos brasileiros (BCB, IPEA, RFB, IBGE). Use para descobrir quais séries estão disponíveis.",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"query": {
							Type:        "string",
							Description: "Termo de busca (ex: 'IPCA', 'câmbio', 'PIB', 'desemprego', 'salário mínimo')",
						},
						"source": {
							Type:        "string",
							Description: "Filtrar por fonte específica. Se omitido, busca em todas.",
							Enum:        []string{"bcb", "ipea", "rfb", "ibge"},
						},
						"limit": {
							Type:        "integer",
							Description: "Número máximo de resultados (padrão 20, máximo 100)",
						},
					},
					Required: []string{"query"},
				},
			},
		},
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "get_series",
				Description: "Obtém os valores históricos de uma série específica por código. Use após search_data para obter os dados de uma série encontrada. Para BCB use o código numérico (ex: '433' para IPCA). Para IPEA use o código alfanumérico (ex: 'PRECOS12_IPCA12'). Para RFB use o CNPJ básico (8 dígitos).",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"source": {
							Type:        "string",
							Description: "Fonte dos dados",
							Enum:        []string{"bcb", "ipea", "rfb"},
						},
						"series_id": {
							Type:        "string",
							Description: "Código da série ou CNPJ básico (8 dígitos para RFB)",
						},
						"start_date": {
							Type:        "string",
							Description: "Data inicial no formato DD/MM/AAAA (BCB) ou AAAA-MM-DD (IPEA). Opcional.",
						},
						"end_date": {
							Type:        "string",
							Description: "Data final no formato DD/MM/AAAA (BCB) ou AAAA-MM-DD (IPEA). Opcional.",
						},
					},
					Required: []string{"source", "series_id"},
				},
			},
		},
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "query_db",
				Description: "Executa uma consulta SQL read-only no banco de dados local da govdata API. Permite análises customizadas cruzando dados de múltiplas fontes. Tabelas disponíveis: bcb_series, bcb_valores, ibge_localidades, ipea_series, ipea_valores, ipea_temas, rfb_empresas, rfb_estabelecimentos, rfb_socios, rfb_cnaes, rfb_municipios, rfb_naturezas, rfb_qualificacoes, rfb_motivos, rfb_paises.",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"sql": {
							Type:        "string",
							Description: "Consulta SQL SELECT válida. Apenas leitura (SELECT). Exemplos: 'SELECT codigo, nome FROM bcb_series', 'SELECT RAZAO_SOCIAL, CNPJ_BASICO FROM rfb_empresas LIMIT 10'",
						},
						"limit": {
							Type:        "integer",
							Description: "Limite de linhas retornadas (padrão 1000, máximo 10000)",
						},
					},
					Required: []string{"sql"},
				},
			},
		},
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "fetch_data",
				Description: "Dispara a coleta de dados de uma fonte externa e armazena no banco local. Use quando os dados necessários não estiverem no banco (get_series retornar vazio). A coleta é assíncrona; aguarde alguns segundos e tente get_series novamente.",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"source": {
							Type:        "string",
							Description: "Fonte para coletar",
							Enum:        []string{"bcb", "ipea", "ibge"},
						},
						"series_id": {
							Type:        "string",
							Description: "Código da série (obrigatório para BCB; opcional para IPEA — se omitido coleta todos os metadados)",
						},
					},
					Required: []string{"source"},
				},
			},
		},
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "get_schema",
				Description: "Retorna o schema detalhado de uma fonte de dados (tabelas, campos, tipos). Use para entender a estrutura antes de escrever uma query_db.",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"source": {
							Type:        "string",
							Description: "Fonte cujo schema se deseja. Se omitido, retorna todas as fontes.",
							Enum:        []string{"bcb", "ipea", "rfb", "ibge"},
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "get_company",
				Description: "Busca informações cadastrais de uma empresa brasileira por CNPJ ou razão social. Retorna dados da Receita Federal (RFB): razão social, CNAE, situação cadastral, endereço, sócios e natureza jurídica.",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"cnpj": {
							Type:        "string",
							Description: "CNPJ com ou sem formatação (ex: '00.000.000/0001-00' ou '00000000000100'). Use os 8 primeiros dígitos para buscar todas as filiais.",
						},
						"razao_social": {
							Type:        "string",
							Description: "Parte do nome da empresa para busca textual (alternativa ao CNPJ).",
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "get_economic_indicator",
				Description: "Obtém o valor mais recente e a série histórica de um indicador econômico brasileiro por nome. Busca automaticamente nas fontes BCB e IPEA. Indicadores suportados: 'IPCA', 'SELIC', 'CDI', 'PIB', 'câmbio USD', 'desemprego', 'salário mínimo', 'dívida pública', 'reservas internacionais', 'IGP-M'.",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"indicator": {
							Type:        "string",
							Description: "Nome do indicador econômico desejado",
						},
						"period": {
							Type:        "string",
							Description: "Período desejado: 'ultimo' (valor mais recente), '12m' (últimos 12 meses), '5a' (últimos 5 anos), 'historico' (toda a série). Padrão: 'ultimo'",
							Enum:        []string{"ultimo", "12m", "5a", "historico"},
						},
					},
					Required: []string{"indicator"},
				},
			},
		},
		{
			Type: "function",
			Function: FunctionSpec{
				Name:        "list_localities",
				Description: "Lista estados (UF) ou municípios brasileiros do IBGE. Útil para filtros geográficos e análises regionais.",
				Parameters: ParameterSpec{
					Type: "object",
					Properties: map[string]PropertySpec{
						"level": {
							Type:        "string",
							Description: "Nível geográfico desejado",
							Enum:        []string{"UF", "municipio"},
						},
						"uf": {
							Type:        "string",
							Description: "Sigla do estado para filtrar municípios (ex: 'SP', 'RJ'). Ignorado se level='UF'.",
						},
						"search": {
							Type:        "string",
							Description: "Termo de busca no nome da localidade. Opcional.",
						},
					},
					Required: []string{"level"},
				},
			},
		},
	}
}

// Executor executa tools contra a API govdata.
type Executor struct {
	baseURL    string
	httpClient *http.Client
}

// NewExecutor cria um executor apontando para a API govdata.
func NewExecutor(baseURL string) *Executor {
	return &Executor{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

// Execute executa uma tool pelo nome com os argumentos fornecidos.
func (e *Executor) Execute(name string, args map[string]any) (string, error) {
	switch name {
	case "search_data":
		return e.execSearch(args)
	case "get_series":
		return e.execGetSeries(args)
	case "query_db":
		return e.execQuery(args)
	case "fetch_data":
		return e.execFetch(args)
	case "get_schema":
		return e.execSchema(args)
	case "get_company":
		return e.execGetCompany(args)
	case "get_economic_indicator":
		return e.execGetIndicator(args)
	case "list_localities":
		return e.execListLocalities(args)
	default:
		return "", fmt.Errorf("tool desconhecida: %s", name)
	}
}

func (e *Executor) execSearch(args map[string]any) (string, error) {
	q := strArg(args, "query")
	if q == "" {
		return "", fmt.Errorf("'query' é obrigatório")
	}
	params := url.Values{"q": {q}}
	if s := strArg(args, "source"); s != "" {
		params.Set("source", s)
	}
	if lim := intArg(args, "limit"); lim > 0 {
		params.Set("limit", fmt.Sprintf("%d", lim))
	}
	return e.get("/search?" + params.Encode())
}

func (e *Executor) execGetSeries(args map[string]any) (string, error) {
	source := strArg(args, "source")
	sid := strArg(args, "series_id")
	if source == "" || sid == "" {
		return "", fmt.Errorf("'source' e 'series_id' são obrigatórios")
	}
	params := url.Values{}
	if s := strArg(args, "start_date"); s != "" {
		params.Set("start_date", s)
	}
	if s := strArg(args, "end_date"); s != "" {
		params.Set("end_date", s)
	}
	path := fmt.Sprintf("/data/%s/%s", source, url.PathEscape(sid))
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	return e.get(path)
}

func (e *Executor) execQuery(args map[string]any) (string, error) {
	sqlStr := strArg(args, "sql")
	if sqlStr == "" {
		return "", fmt.Errorf("'sql' é obrigatório")
	}
	body := map[string]any{"sql": sqlStr}
	if lim := intArg(args, "limit"); lim > 0 {
		body["limit"] = lim
	}
	return e.post("/query", body)
}

func (e *Executor) execFetch(args map[string]any) (string, error) {
	source := strArg(args, "source")
	if source == "" {
		return "", fmt.Errorf("'source' é obrigatório")
	}
	body := map[string]any{"source": source}
	if s := strArg(args, "series_id"); s != "" {
		body["series_id"] = s
	}
	return e.post("/fetch", body)
}

func (e *Executor) execSchema(args map[string]any) (string, error) {
	source := strArg(args, "source")
	if source != "" {
		return e.get("/schema/" + source)
	}
	return e.get("/schema")
}

func (e *Executor) execGetCompany(args map[string]any) (string, error) {
	cnpj := strArg(args, "cnpj")
	razao := strArg(args, "razao_social")

	if cnpj == "" && razao == "" {
		return "", fmt.Errorf("forneça 'cnpj' ou 'razao_social'")
	}

	if cnpj != "" {
		cnpj = strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, cnpj)
		basico := cnpj
		if len(cnpj) >= 8 {
			basico = cnpj[:8]
		}
		empSQL := fmt.Sprintf(
			`SELECT e.CNPJ_BASICO, e.RAZAO_SOCIAL, e.NATUREZA_JURIDICA, e.CAPITAL_SOCIAL, e.PORTE_EMPRESA,
			 n.DESCRICAO as NATUREZA_DESCRICAO
			 FROM rfb_empresas e LEFT JOIN rfb_naturezas n ON e.NATUREZA_JURIDICA = n.CODIGO
			 WHERE e.CNPJ_BASICO = '%s'`, basico)

		estSQL := fmt.Sprintf(
			`SELECT es.CNPJ_BASICO, es.CNPJ_ORDEM, es.CNPJ_DV, es.NOME_FANTASIA,
			 es.SITUACAO_CADASTRAL, es.DATA_INICIO_ATIVIDADE, es.CNAE_FISCAL_PRINCIPAL,
			 c.DESCRICAO as CNAE_DESCRICAO, es.UF, es.MUNICIPIO, m.DESCRICAO as MUNICIPIO_NOME,
			 es.LOGRADOURO, es.NUMERO, es.BAIRRO, es.CEP
			 FROM rfb_estabelecimentos es
			 LEFT JOIN rfb_cnaes c ON es.CNAE_FISCAL_PRINCIPAL = c.CODIGO
			 LEFT JOIN rfb_municipios m ON es.MUNICIPIO = m.CODIGO
			 WHERE es.CNPJ_BASICO = '%s'`, basico)

		socSQL := fmt.Sprintf(
			`SELECT s.NOME_SOCIO_RAZAO_SOCIAL, s.CNPJ_CPF_SOCIO, s.DATA_ENTRADA_SOCIEDADE,
			 q.DESCRICAO as QUALIFICACAO
			 FROM rfb_socios s LEFT JOIN rfb_qualificacoes q ON s.QUALIFICACAO_SOCIO = q.CODIGO
			 WHERE s.CNPJ_BASICO = '%s'`, basico)

		emp, _ := e.post("/query", map[string]any{"sql": empSQL})
		est, _ := e.post("/query", map[string]any{"sql": estSQL})
		soc, _ := e.post("/query", map[string]any{"sql": socSQL})

		return fmt.Sprintf(`{"cnpj_basico":"%s","empresa":%s,"estabelecimentos":%s,"socios":%s}`,
			basico, jsonRows(emp), jsonRows(est), jsonRows(soc)), nil
	}

	return e.get("/search?" + url.Values{"q": {razao}, "source": {"rfb"}, "limit": {"20"}}.Encode())
}

func (e *Executor) execGetIndicator(args map[string]any) (string, error) {
	indicator := strings.ToLower(strArg(args, "indicator"))
	period := strArg(args, "period")
	if period == "" {
		period = "ultimo"
	}

	type indicatorDef struct {
		source string
		code   string
		name   string
	}
	catalog := map[string]indicatorDef{
		"ipca":                    {"bcb", "433", "IPCA - Índice Nacional de Preços ao Consumidor Amplo"},
		"selic":                   {"bcb", "11", "Taxa SELIC Over"},
		"cdi":                     {"bcb", "12", "Taxa CDI"},
		"cambio":                  {"bcb", "1", "Taxa de câmbio BRL/USD"},
		"câmbio":                  {"bcb", "1", "Taxa de câmbio BRL/USD"},
		"cambio usd":              {"bcb", "1", "Taxa de câmbio BRL/USD"},
		"câmbio usd":              {"bcb", "1", "Taxa de câmbio BRL/USD"},
		"dólar":                   {"bcb", "1", "Taxa de câmbio BRL/USD"},
		"igp-m":                   {"bcb", "189", "IGP-M - Índice Geral de Preços do Mercado"},
		"igpm":                    {"bcb", "189", "IGP-M - Índice Geral de Preços do Mercado"},
		"pib":                     {"bcb", "4189", "PIB nominal"},
		"desemprego":              {"bcb", "13522", "Taxa de desemprego"},
		"desocupação":             {"bcb", "13522", "Taxa de desemprego"},
		"dívida pública":          {"bcb", "7326", "Dívida pública total"},
		"divida publica":          {"bcb", "7326", "Dívida pública total"},
		"reservas internacionais": {"bcb", "20543", "Reservas internacionais"},
		"salário mínimo":          {"ipea", "MTE12_SALMIN12", "Salário mínimo nominal"},
		"salario minimo":          {"ipea", "MTE12_SALMIN12", "Salário mínimo nominal"},
		"ipca ipea":               {"ipea", "PRECOS12_IPCA12", "IPCA (IPEA)"},
		"pib ipea":                {"ipea", "BM12_PIB12", "PIB (IPEA)"},
	}

	var def indicatorDef
	var found bool
	for key, d := range catalog {
		if strings.Contains(indicator, key) || strings.Contains(key, indicator) {
			def = d
			found = true
			break
		}
	}
	if !found {
		results, _ := e.get("/search?" + url.Values{"q": {strArg(args, "indicator")}, "limit": {"5"}}.Encode())
		return fmt.Sprintf(`{"aviso":"indicador não encontrado no catálogo, resultado da busca:","resultados":%s}`, results), nil
	}

	now := time.Now()
	var startDate string
	switch period {
	case "12m":
		startDate = now.AddDate(0, -12, 0).Format("02/01/2006")
	case "5a":
		startDate = now.AddDate(-5, 0, 0).Format("02/01/2006")
	case "historico":
		startDate = ""
	default:
		startDate = now.AddDate(0, -3, 0).Format("02/01/2006")
	}

	params := url.Values{}
	if startDate != "" {
		params.Set("start_date", startDate)
	}
	path := fmt.Sprintf("/data/%s/%s", def.source, url.PathEscape(def.code))
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	result, err := e.get(path)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(`{"indicador":"%s","fonte":"%s","codigo":"%s","periodo":"%s","dados":%s}`,
		def.name, def.source, def.code, period, result), nil
}

func (e *Executor) execListLocalities(args map[string]any) (string, error) {
	level := strArg(args, "level")
	uf := strArg(args, "uf")
	search := strArg(args, "search")

	var sqlStr string
	switch level {
	case "UF":
		sqlStr = `SELECT id, nome, sigla, regiao_nome FROM ibge_localidades WHERE nivel = 'UF'`
		if search != "" {
			sqlStr += fmt.Sprintf(` AND (nome LIKE '%%%s%%' OR sigla LIKE '%%%s%%')`, search, search)
		}
		sqlStr += ` ORDER BY nome`
	case "municipio":
		sqlStr = `SELECT id, nome, sigla as uf FROM ibge_localidades WHERE nivel = 'municipio'`
		if uf != "" {
			sqlStr += fmt.Sprintf(` AND sigla = '%s'`, strings.ToUpper(uf))
		}
		if search != "" {
			sqlStr += fmt.Sprintf(` AND nome LIKE '%%%s%%'`, search)
		}
		sqlStr += ` ORDER BY nome`
		if uf == "" && search == "" {
			sqlStr += ` LIMIT 100`
		}
	default:
		return "", fmt.Errorf("'level' deve ser 'UF' ou 'municipio'")
	}

	return e.post("/query", map[string]any{"sql": sqlStr, "limit": 5570})
}

func (e *Executor) get(path string) (string, error) {
	resp, err := e.httpClient.Get(e.baseURL + path)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body), nil
}

func (e *Executor) post(path string, payload any) (string, error) {
	b, _ := json.Marshal(payload)
	resp, err := e.httpClient.Post(e.baseURL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return "", fmt.Errorf("POST %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body), nil
}

func strArg(args map[string]any, key string) string {
	if v, ok := args[key]; ok {
		return fmt.Sprintf("%v", v)
	}
	return ""
}

func intArg(args map[string]any, key string) int {
	if v, ok := args[key]; ok {
		switch n := v.(type) {
		case int:
			return n
		case float64:
			return int(n)
		case json.Number:
			i, _ := n.Int64()
			return int(i)
		}
	}
	return 0
}

// jsonRows extrai o array "rows" de uma resposta JSON de /query.
func jsonRows(jsonStr string) string {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonStr), &m); err != nil {
		return "[]"
	}
	if rows, ok := m["rows"]; ok {
		return string(rows)
	}
	return jsonStr
}
