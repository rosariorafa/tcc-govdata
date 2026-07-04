// Package db gerencia o banco de dados SQLite local da govdata API.
package db

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	_ "modernc.org/sqlite"
)

// DB é o banco de dados SQLite da aplicação.
type DB struct {
	*sql.DB
}

// Open abre (ou cria) o banco de dados SQLite no caminho indicado.
func Open(dbPath string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("criar diretório do banco: %w", err)
	}
	sqlDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("abrir sqlite: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	db := &DB{sqlDB}
	if err := db.createSchema(); err != nil {
		return nil, fmt.Errorf("criar schema: %w", err)
	}
	log.Printf("[db] banco aberto: %s", dbPath)
	return db, nil
}

// createSchema cria todas as tabelas se ainda não existirem.
func (db *DB) createSchema() error {
	stmts := []string{
		// ── BCB SGS ──────────────────────────────────────────────────────────
		`CREATE TABLE IF NOT EXISTS bcb_series (
			codigo     TEXT PRIMARY KEY,
			nome       TEXT,
			unidade    TEXT,
			frequencia TEXT,
			fonte      TEXT,
			coletado_em TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS bcb_valores (
			serie_codigo TEXT NOT NULL,
			data         TEXT NOT NULL,
			valor        REAL,
			PRIMARY KEY (serie_codigo, data),
			FOREIGN KEY (serie_codigo) REFERENCES bcb_series(codigo)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bcb_valores_serie ON bcb_valores(serie_codigo)`,

		// ── IBGE SIDRA ───────────────────────────────────────────────────────
		`CREATE TABLE IF NOT EXISTS ibge_agregados (
			id         TEXT PRIMARY KEY,
			nome       TEXT,
			url        TEXT,
			coletado_em TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS ibge_localidades (
			id          INTEGER PRIMARY KEY,
			nome        TEXT,
			sigla       TEXT,
			nivel       TEXT,
			regiao_id   INTEGER,
			regiao_nome TEXT,
			coletado_em TEXT
		)`,

		// ── IPEA ─────────────────────────────────────────────────────────────
		`CREATE TABLE IF NOT EXISTS ipea_series (
			SERCODIGO    TEXT PRIMARY KEY,
			SERNOME      TEXT,
			SERCOMENTARIO TEXT,
			BASNOME      TEXT,
			FNTSIGLA     TEXT,
			FNTNOME      TEXT,
			FNTURL       TEXT,
			PERNOME      TEXT,
			UNINOME      TEXT,
			MULNOME      TEXT,
			SERSTATUS    TEXT,
			TEMCODIGO    INTEGER,
			PAICODIGO    TEXT,
			SERNUMERICA  INTEGER,
			SERATUALIZACAO TEXT,
			coletado_em  TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS ipea_valores (
			SERCODIGO TEXT NOT NULL,
			TERCODIGO TEXT,
			VALDATA   TEXT,
			VALVALOR  REAL,
			PRIMARY KEY (SERCODIGO, VALDATA, TERCODIGO),
			FOREIGN KEY (SERCODIGO) REFERENCES ipea_series(SERCODIGO)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ipea_valores_serie ON ipea_valores(SERCODIGO)`,
		`CREATE TABLE IF NOT EXISTS ipea_temas (
			TEMCODIGO  INTEGER PRIMARY KEY,
			TEMNOME    TEXT,
			TEMCODPAI  INTEGER,
			coletado_em TEXT
		)`,

		// ── RFB CNPJ Bulk ────────────────────────────────────────────────────
		`CREATE TABLE IF NOT EXISTS rfb_empresas (
			CNPJ_BASICO               TEXT PRIMARY KEY,
			RAZAO_SOCIAL              TEXT,
			NATUREZA_JURIDICA         TEXT,
			QUALIFICACAO_RESPONSAVEL  TEXT,
			CAPITAL_SOCIAL            TEXT,
			PORTE_EMPRESA             TEXT,
			ENTE_FED_RESPONSAVEL      TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_rfb_empresas_razao ON rfb_empresas(RAZAO_SOCIAL)`,

		`CREATE TABLE IF NOT EXISTS rfb_estabelecimentos (
			CNPJ_BASICO               TEXT NOT NULL,
			CNPJ_ORDEM                TEXT NOT NULL,
			CNPJ_DV                   TEXT NOT NULL,
			IDENTIFICADOR_MATRIZ_FILIAL TEXT,
			NOME_FANTASIA             TEXT,
			SITUACAO_CADASTRAL        TEXT,
			DATA_SITUACAO_CADASTRAL   TEXT,
			MOTIVO_SITUACAO_CADASTRAL TEXT,
			NOME_CIDADE_EXTERIOR      TEXT,
			PAIS                      TEXT,
			DATA_INICIO_ATIVIDADE     TEXT,
			CNAE_FISCAL_PRINCIPAL     TEXT,
			CNAE_FISCAL_SECUNDARIA    TEXT,
			TIPO_LOGRADOURO           TEXT,
			LOGRADOURO                TEXT,
			NUMERO                    TEXT,
			COMPLEMENTO               TEXT,
			BAIRRO                    TEXT,
			CEP                       TEXT,
			UF                        TEXT,
			MUNICIPIO                 TEXT,
			DDD_1                     TEXT,
			TELEFONE_1                TEXT,
			DDD_2                     TEXT,
			TELEFONE_2                TEXT,
			DDD_FAX                   TEXT,
			FAX                       TEXT,
			CORREIO_ELETRONICO        TEXT,
			SITUACAO_ESPECIAL         TEXT,
			DATA_SITUACAO_ESPECIAL    TEXT,
			PRIMARY KEY (CNPJ_BASICO, CNPJ_ORDEM, CNPJ_DV),
			FOREIGN KEY (CNPJ_BASICO) REFERENCES rfb_empresas(CNPJ_BASICO)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_rfb_estab_cnpj ON rfb_estabelecimentos(CNPJ_BASICO)`,
		`CREATE INDEX IF NOT EXISTS idx_rfb_estab_uf   ON rfb_estabelecimentos(UF)`,
		`CREATE INDEX IF NOT EXISTS idx_rfb_estab_situacao ON rfb_estabelecimentos(SITUACAO_CADASTRAL)`,
		`CREATE INDEX IF NOT EXISTS idx_rfb_estab_municipio ON rfb_estabelecimentos(MUNICIPIO)`,

		`CREATE TABLE IF NOT EXISTS rfb_socios (
			id                        INTEGER PRIMARY KEY AUTOINCREMENT,
			CNPJ_BASICO               TEXT NOT NULL,
			IDENTIFICADOR_SOCIO       TEXT,
			NOME_SOCIO_RAZAO_SOCIAL   TEXT,
			CNPJ_CPF_SOCIO            TEXT,
			QUALIFICACAO_SOCIO        TEXT,
			DATA_ENTRADA_SOCIEDADE    TEXT,
			PAIS                      TEXT,
			REPRESENTANTE_LEGAL       TEXT,
			NOME_REPRESENTANTE        TEXT,
			QUALIF_REPRESENTANTE_LEGAL TEXT,
			FAIXA_ETARIA              TEXT,
			FOREIGN KEY (CNPJ_BASICO) REFERENCES rfb_empresas(CNPJ_BASICO)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_rfb_socios_cnpj ON rfb_socios(CNPJ_BASICO)`,

		`CREATE TABLE IF NOT EXISTS rfb_cnaes (
			CODIGO    TEXT PRIMARY KEY,
			DESCRICAO TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS rfb_municipios (
			CODIGO    TEXT PRIMARY KEY,
			DESCRICAO TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS rfb_naturezas (
			CODIGO    TEXT PRIMARY KEY,
			DESCRICAO TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS rfb_qualificacoes (
			CODIGO    TEXT PRIMARY KEY,
			DESCRICAO TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS rfb_motivos (
			CODIGO    TEXT PRIMARY KEY,
			DESCRICAO TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS rfb_paises (
			CODIGO    TEXT PRIMARY KEY,
			DESCRICAO TEXT
		)`,

		// ── Controle de coleta ────────────────────────────────────────────────
		`CREATE TABLE IF NOT EXISTS coleta_log (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			fonte       TEXT NOT NULL,
			recurso     TEXT,
			status      TEXT,
			mensagem    TEXT,
			iniciado_em TEXT,
			concluido_em TEXT
		)`,
	}

	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("executar DDL: %w\nSQL: %s", err, stmt)
		}
	}
	return nil
}

// QueryReadOnly executa uma query SELECT de forma segura (bloqueia DDL/DML).
func (db *DB) QueryReadOnly(query string, args ...any) (*sql.Rows, error) {
	if !isReadOnly(query) {
		return nil, fmt.Errorf("apenas queries SELECT são permitidas")
	}
	return db.Query(query, args...)
}

func isReadOnly(q string) bool {
	trimmed := strings.TrimLeftFunc(q, unicode.IsSpace)
	if trimmed == "" || strings.Contains(trimmed, ";") {
		return false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToUpper(fields[0]) {
	case "SELECT", "WITH", "EXPLAIN":
		return true
	}
	return false
}
