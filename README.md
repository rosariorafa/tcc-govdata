# GovData API

GovData is a local Go API for storing and querying Brazilian public data in SQLite. It includes:

- HTTP server for schema inspection, read-only SQL, search, stored data lookup, collection status, and agent tool calls.
- Collectors for BCB SGS, IPEA Ipeadata, and IBGE Localidades.
- Receita Federal CNPJ bulk importer for local ZIP/CSV files.
- MCP stdio server that exposes the API as agent tools.

## Build

```powershell
go build -o govdata-server.exe ./govdata/cmd/server
go build -o govdata-agent.exe ./govdata/cmd/agent
go build -o rfb_import.exe ./govdata/cmd/rfb_import
go build -o rfb_cnpj_fetch.exe ./govdata/cmd/rfb_cnpj_fetch
```

## Run

```powershell
.\govdata-server.exe --addr :8080 --db .\govdata.db
```

```powershell
.\govdata-agent.exe -api http://localhost:8080
```

```powershell
.\rfb_import.exe -db .\govdata.db -file C:\path\to\Empresas0.zip -type empresas
```

## HTTP Endpoints

- `GET /`
- `GET /schema`
- `GET /schema/{source}`
- `POST /query`
- `GET /search?q=...&source=...`
- `GET /data/{source}/{series_id}`
- `POST /fetch`
- `GET /status`
- `GET /tools`
- `POST /tools/call`

`/query` accepts read-only SQL only. `/fetch` supports BCB, IPEA, and IBGE. RFB data is imported with `rfb_import.exe`.

## MCP Tools

- `search_data`
- `get_series`
- `query_db`
- `fetch_data`
- `get_schema`
- `get_company`
- `get_economic_indicator`
- `list_localities`

Agent usage notes are in `skills/`.

## Tests

```powershell
go test ./...
go test ./... -cover
go test -tags integration -run TestRFB ./govdata/internal/api/
```

Integration tests may contact public APIs when run without a focused `-run` filter.
