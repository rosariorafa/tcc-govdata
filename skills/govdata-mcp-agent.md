# GovData MCP Agent Skill

Use this when an agent connects through `govdata-agent` instead of direct HTTP.

## Startup

Run the HTTP API first, then start the MCP server:

```powershell
.\govdata-agent.exe -api http://localhost:8080
```

The MCP server communicates over stdio with JSON-RPC 2.0 and exposes tools through `tools/list` and `tools/call`.

## Tool Selection

- `get_schema`: inspect tables before generating SQL.
- `search_data`: find available series, companies, CNAEs, or localities.
- `get_series`: read stored BCB, IPEA, or RFB records by source and id.
- `query_db`: run read-only SQL for custom analysis.
- `fetch_data`: collect BCB, IPEA, or IBGE data when missing.
- `get_company`: look up RFB company details by CNPJ or company name.
- `get_economic_indicator`: resolve common economic indicators such as IPCA, SELIC, PIB, and CDI.
- `list_localities`: list IBGE states or municipalities.

## Safe Query Pattern

1. Use `get_schema`.
2. Use `search_data` to confirm identifiers.
3. Prefer `get_series`, `get_company`, or `list_localities`.
4. Use `query_db` for joins and aggregations.
5. Never issue write SQL through `query_db`.

## Example Tool Calls

```json
{
  "name": "search_data",
  "arguments": {"query": "IPCA", "source": "bcb", "limit": 5}
}
```

```json
{
  "name": "query_db",
  "arguments": {
    "sql": "SELECT codigo, nome FROM bcb_series WHERE nome LIKE '%IPCA%' LIMIT 10"
  }
}
```

## Error Handling

- If a tool returns empty data, call `get_schema` and `/status` or use `fetch_data` for supported sources.
- If RFB data is missing, import local bulk files with `rfb_import.exe`.
- If public API collection fails, report the source error and retry later rather than fabricating values.
