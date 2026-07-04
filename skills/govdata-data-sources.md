# GovData Data Sources Skill

Use this when maintaining collectors, importer behavior, or source documentation.

## Supported Sources

- BCB SGS: time series from Banco Central do Brasil.
- IBGE Localidades: states and municipalities.
- IPEA Ipeadata: OData v4 metadata and values.
- Receita Federal CNPJ: bulk ZIP/CSV files imported into SQLite.

## Source Documentation

- `docs/data-sources/bcb`: SGS endpoints, samples, and schema.
- `docs/data-sources/ibge`: Localidades and SIDRA notes.
- `docs/data-sources/ipea`: OData endpoints, samples, metadata, and schema.
- `docs/data-sources/rfb`: CNPJ bulk schema, samples, and endpoint notes.

## RFB Import Rules

- Use `rfb_import.exe` or `collectors.ImportRFBFile`.
- Do not parse full RFB files ad hoc.
- Files may be ZIP or direct CSV.
- CSV is ISO-8859-1 and semicolon-delimited.
- Supported types are `empresas`, `estabelecimentos`, `socios`, `cnaes`, `municipios`, `naturezas`, `qualificacoes`, `motivos`, and `paises`.

## Testing Expectations

- Fast tests should use local fixtures in `govdata/testdata/rfb`.
- Network-dependent tests belong behind the `integration` build tag.
- Do not require full RFB downloads in automated tests.
- Keep sample files small and deterministic.

## Maintenance Notes

- Preserve read-only access through the public API and MCP tools.
- Keep full raw downloads out of Git.
- Update `docs/data-sources` when source schemas or endpoint behavior changes.
