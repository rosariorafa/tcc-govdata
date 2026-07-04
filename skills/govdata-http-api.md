# GovData HTTP API Skill

Use this when an agent needs to inspect or query the local GovData HTTP server.

## Preconditions

- Start the server with `govdata-server.exe --addr :8080 --db .\govdata.db`.
- Treat `/query` as read-only. Use only `SELECT`, `WITH`, or `EXPLAIN`.
- Check `/status` before assuming data is loaded.

## Discovery Flow

1. Call `GET /schema` to list available sources and tables.
2. Call `GET /schema/{source}` for source-specific fields.
3. Use `GET /search?q={term}&source={source}` to find known series, companies, CNAEs, or localities.
4. Use `GET /data/{source}/{series_id}` for stored BCB, IPEA, or RFB rows.
5. Use `POST /query` only when the built-in endpoints do not answer the question.

## Common Requests

Search for IPCA series:

```http
GET /search?q=IPCA&source=bcb
```

Read a BCB series already stored locally:

```http
GET /data/bcb/433
```

Run read-only SQL:

```json
POST /query
{
  "sql": "SELECT CNPJ_BASICO, RAZAO_SOCIAL FROM rfb_empresas LIMIT 10",
  "limit": 10
}
```

## Collection Notes

- `POST /fetch` supports BCB, IPEA, and IBGE collection.
- RFB CNPJ bulk data is imported with `rfb_import.exe`, not through HTTP download.
- External source collection can be slow or temporarily fail because it depends on public APIs.
