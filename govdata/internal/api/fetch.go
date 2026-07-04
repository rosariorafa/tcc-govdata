package api

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"tcc-dados-publicos/govdata/internal/collectors"
)

// callBCBFetch busca uma série BCB SGS por código numérico.
// Séries comuns:
//
//	1 = USD/BRL PTAX  |  433 = IPCA  |  4189 = Taxa SELIC
func callBCBFetch(db *sql.DB, codigo int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Mapeia os metadados mais comuns — séries não catalogadas usam placeholder
	meta := bcbSeriesMeta(codigo)
	return collectors.FetchBCBSeries(ctx, db, codigo, meta.Nome, meta.Unidade, meta.Freq, meta.Fonte)
}

type bcbMeta struct {
	Nome    string
	Unidade string
	Freq    string
	Fonte   string
}

func bcbSeriesMeta(codigo int) bcbMeta {
	known := map[int]bcbMeta{
		1:     {"Taxa de câmbio - Dólar americano (compra) - R$", "R$/US$", "diária", "BCB/DEMAP"},
		4:     {"Taxa de câmbio - Dólar americano (venda) - R$", "R$/US$", "diária", "BCB/DEMAP"},
		433:   {"IPCA - Variação mensal", "%", "mensal", "IBGE/BCB"},
		4189:  {"Taxa de juros - Selic", "% a.a.", "diária", "BCB/DEMAB"},
		11:    {"Taxa de juros - CDI", "% a.a.", "diária", "CETIP/BCB"},
		12:    {"Taxa de juros - CDI (percentual do CDI)", "%", "diária", "CETIP/BCB"},
		13522: {"IPCA - Número-índice (dez. 1993 = 100)", "Número-índice", "mensal", "IBGE/BCB"},
	}
	if m, ok := known[codigo]; ok {
		return m
	}
	return bcbMeta{
		Nome:    fmt.Sprintf("Série BCB SGS %d", codigo),
		Unidade: "-",
		Freq:    "variável",
		Fonte:   "BCB SGS",
	}
}

// callIPEAValores busca valores de uma série IPEA pelo código.
func callIPEAValores(db *sql.DB, serCodigo string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	return collectors.FetchIPEAValores(ctx, db, serCodigo)
}

// callIPEAMetadados coleta todos os metadados do IPEA (temas + séries).
func callIPEAMetadados(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	if err := collectors.FetchIPEATemas(ctx, db); err != nil {
		return fmt.Errorf("ipea temas: %w", err)
	}
	return collectors.FetchIPEAMetadados(ctx, db)
}

// callIBGELocalidades coleta estados e municípios do IBGE.
func callIBGELocalidades(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	return collectors.FetchIBGELocalidades(ctx, db)
}
