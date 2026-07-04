// Servidor MCP (Model Context Protocol) para a govdata API.
// Expõe as tools como um servidor MCP sobre stdio (JSON-RPC 2.0).
// Compatível com: Claude Desktop, Cursor, Continue.dev, e qualquer cliente MCP.
//
// Uso:
//
//	govdata-agent [-api http://localhost:8080]
//
// Configuração no claude_desktop_config.json / .cursor/mcp.json:
//
//	{
//	  "mcpServers": {
//	    "govdata": {
//	      "command": "C:/caminho/govdata-agent.exe",
//	      "args": ["-api", "http://localhost:8080"]
//	    }
//	  }
//	}
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"

	"tcc-dados-publicos/govdata/internal/tools"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func main() {
	apiURL := flag.String("api", "http://localhost:8080", "URL base da govdata API")
	flag.Parse()

	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ltime | log.Lshortfile)
	log.Printf("[mcp] govdata-agent iniciado — api: %s", *apiURL)

	executor := tools.NewExecutor(*apiURL)
	defs := tools.AllTools()

	mcpTools := make([]mcpTool, len(defs))
	for i, d := range defs {
		schema := map[string]any{
			"type":       d.Function.Parameters.Type,
			"properties": map[string]any{},
		}
		props := schema["properties"].(map[string]any)
		for pName, pSpec := range d.Function.Parameters.Properties {
			p := map[string]any{
				"type":        pSpec.Type,
				"description": pSpec.Description,
			}
			if len(pSpec.Enum) > 0 {
				p["enum"] = pSpec.Enum
			}
			props[pName] = p
		}
		if len(d.Function.Parameters.Required) > 0 {
			schema["required"] = d.Function.Parameters.Required
		}
		mcpTools[i] = mcpTool{
			Name:        d.Function.Name,
			Description: d.Function.Description,
			InputSchema: schema,
		}
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 10*1024*1024), 10*1024*1024)
	enc := json.NewEncoder(os.Stdout)

	sendResponse := func(resp jsonRPCResponse) {
		if err := enc.Encode(resp); err != nil {
			log.Printf("[mcp] erro ao enviar resposta: %v", err)
		}
	}

	sendError := func(id json.RawMessage, code int, msg string) {
		sendResponse(jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &jsonRPCError{Code: code, Message: msg},
		})
	}

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var req jsonRPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			log.Printf("[mcp] parse error: %v", err)
			sendError(nil, -32700, "parse error")
			continue
		}

		log.Printf("[mcp] %s (id=%s)", req.Method, string(req.ID))

		switch req.Method {

		case "initialize":
			sendResponse(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"protocolVersion": "2024-11-05",
					"serverInfo": map[string]any{
						"name":    "govdata-mcp",
						"version": "0.1.0",
					},
					"capabilities": map[string]any{
						"tools": map[string]any{},
					},
				},
			})

		case "notifications/initialized":
			log.Println("[mcp] cliente inicializado")

		case "tools/list":
			sendResponse(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"tools": mcpTools,
				},
			})

		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &params); err != nil {
				sendError(req.ID, -32602, "invalid params: "+err.Error())
				continue
			}
			if params.Arguments == nil {
				params.Arguments = map[string]any{}
			}

			result, err := executor.Execute(params.Name, params.Arguments)
			if err != nil {
				sendResponse(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"isError": true,
						"content": []map[string]any{
							{"type": "text", "text": fmt.Sprintf("Erro: %v", err)},
						},
					},
				})
				continue
			}

			var pretty any
			if json.Unmarshal([]byte(result), &pretty) == nil {
				b, _ := json.MarshalIndent(pretty, "", "  ")
				result = string(b)
			}

			sendResponse(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": result},
					},
				},
			})

		case "ping":
			sendResponse(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]any{},
			})

		default:
			sendError(req.ID, -32601, fmt.Sprintf("método não implementado: %s", req.Method))
		}
	}

	if err := scanner.Err(); err != nil {
		log.Fatalf("[mcp] stdin error: %v", err)
	}
	log.Println("[mcp] stdin fechado — encerrando")
}
