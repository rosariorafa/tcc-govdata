// Endpoint HTTP que expõe as agent tools em formato OpenAI function-calling.
// Integrado ao servidor principal da govdata API.
package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"tcc-dados-publicos/govdata/internal/tools"
)

// registerToolsRoutes registra os endpoints de tools no servidor.
func (s *Server) registerToolsRoutes() {
	executor := tools.NewExecutor(fmt.Sprintf("http://localhost%s", s.addr))

	// GET /tools — lista todas as tools em formato OpenAI
	s.mux.HandleFunc("GET /tools", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"tools":       tools.AllTools(),
			"total":       len(tools.AllTools()),
			"description": "Agent tools para dados públicos brasileiros (BCB, IPEA, IBGE, RFB)",
			"usage": map[string]any{
				"openai": "Passe tools=<lista> na chamada à API OpenAI chat completions",
				"mcp":    "Use govdata-agent.exe como servidor MCP (stdio JSON-RPC 2.0)",
				"http":   "POST /tools/call {\"name\":\"tool_name\",\"arguments\":{...}}",
			},
		})
	})

	// POST /tools/call — executa uma tool pelo nome
	s.mux.HandleFunc("POST /tools/call", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "body JSON inválido: "+err.Error())
			return
		}
		if body.Name == "" {
			writeError(w, http.StatusBadRequest, "'name' é obrigatório")
			return
		}
		if body.Arguments == nil {
			body.Arguments = map[string]any{}
		}

		result, err := executor.Execute(body.Name, body.Arguments)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		// Tentar retornar como JSON parseado (não string)
		var parsed any
		if json.Unmarshal([]byte(result), &parsed) == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"tool":   body.Name,
				"result": parsed,
			})
		} else {
			writeJSON(w, http.StatusOK, map[string]any{
				"tool":   body.Name,
				"result": result,
			})
		}
	})
}
