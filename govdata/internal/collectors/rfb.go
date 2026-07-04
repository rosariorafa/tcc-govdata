// Package collectors — importador RFB CNPJ bulk (ZIP/CSV).
//
// Formatos suportados:
//   - arquivo ZIP contendo CSV ISO-8859-1, delimitado por ";" com campos entre aspas duplas.
//   - arquivo CSV direto (sem ZIP).
//
// Tipos: empresas | estabelecimentos | socios | cnaes | municipios | naturezas | qualificacoes | motivos | paises
package collectors

import (
	"archive/zip"
	"bufio"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

// RFBImportResult resume a importação de um arquivo RFB.
type RFBImportResult struct {
	FileType string
	FilePath string
	Inserted int64
	Duration time.Duration
}

// ImportRFBFile importa um arquivo ZIP ou CSV da RFB para o SQLite.
// fileType deve ser um dos: empresas, estabelecimentos, socios, cnaes,
// municipios, naturezas, qualificacoes, motivos, paises.
func ImportRFBFile(ctx context.Context, db *sql.DB, filePath, fileType string) (*RFBImportResult, error) {
	start := time.Now()

	ft := strings.ToLower(fileType)
	if ft == "" {
		ft = inferFileType(filePath)
	}
	if ft == "" {
		return nil, fmt.Errorf("rfb: não foi possível inferir file_type de '%s' — informe explicitamente", filePath)
	}

	importer, ok := rfbImporters[ft]
	if !ok {
		return nil, fmt.Errorf("rfb: file_type desconhecido '%s' (use: %s)", ft, strings.Join(rfbKnownTypes(), ", "))
	}

	readers, cleanup, err := openRFBSource(filePath)
	if err != nil {
		return nil, fmt.Errorf("rfb: abrir fonte '%s': %w", filePath, err)
	}
	defer cleanup()

	var total int64
	for _, r := range readers {
		n, err := importer(ctx, db, r)
		if err != nil {
			return nil, fmt.Errorf("rfb importar %s: %w", ft, err)
		}
		total += n
	}

	res := &RFBImportResult{
		FileType: ft,
		FilePath: filePath,
		Inserted: total,
		Duration: time.Since(start),
	}
	log.Printf("[rfb] %s: %d linhas importadas em %s", ft, total, res.Duration.Round(time.Millisecond))
	return res, nil
}

type rfbImporterFn func(ctx context.Context, db *sql.DB, r io.Reader) (int64, error)

var rfbImporters = map[string]rfbImporterFn{
	"empresas":         importEmpresas,
	"estabelecimentos": importEstabelecimentos,
	"socios":           importSocios,
	"cnaes":            importSimples,
	"municipios":       importSimples,
	"naturezas":        importSimples,
	"qualificacoes":    importSimples,
	"motivos":          importSimples,
	"paises":           importSimples,
}

func rfbKnownTypes() []string {
	ks := make([]string, 0, len(rfbImporters))
	for k := range rfbImporters {
		ks = append(ks, k)
	}
	return ks
}

func inferFileType(path string) string {
	base := strings.ToLower(filepath.Base(path))
	for _, t := range []string{"empresa", "estabele", "socio", "cnae", "municipio", "natureza", "qualificacao", "motivo", "pais"} {
		if strings.Contains(base, t) {
			switch {
			case strings.HasPrefix(t, "empresa"):
				return "empresas"
			case strings.HasPrefix(t, "estabele"):
				return "estabelecimentos"
			case strings.HasPrefix(t, "socio"):
				return "socios"
			case strings.HasPrefix(t, "cnae"):
				return "cnaes"
			case strings.HasPrefix(t, "municipio"):
				return "municipios"
			case strings.HasPrefix(t, "natureza"):
				return "naturezas"
			case strings.HasPrefix(t, "qualificacao"):
				return "qualificacoes"
			case strings.HasPrefix(t, "motivo"):
				return "motivos"
			case strings.HasPrefix(t, "pais"):
				return "paises"
			}
		}
	}
	return ""
}

func openRFBSource(filePath string) ([]io.Reader, func(), error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == ".zip" {
		zr, err := zip.OpenReader(filePath)
		if err != nil {
			return nil, nil, err
		}
		var readers []io.Reader
		for _, f := range zr.File {
			if strings.HasPrefix(f.Name, "__MACOSX") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				zr.Close()
				return nil, nil, fmt.Errorf("abrir %s dentro do ZIP: %w", f.Name, err)
			}
			readers = append(readers, rc)
		}
		return readers, func() { zr.Close() }, nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return nil, nil, err
	}
	return []io.Reader{f}, func() { f.Close() }, nil
}

func newRFBCSVReader(r io.Reader) *csv.Reader {
	dec := transform.NewReader(r, charmap.ISO8859_1.NewDecoder())
	br := bufio.NewReaderSize(dec, 1<<20)
	cr := csv.NewReader(br)
	cr.Comma = ';'
	cr.LazyQuotes = true
	cr.TrimLeadingSpace = true
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true
	return cr
}

// Colunas: CNPJ_BASICO, RAZAO_SOCIAL, NATUREZA_JURIDICA, QUALIFICACAO_RESPONSAVEL,
//          CAPITAL_SOCIAL, PORTE_EMPRESA, ENTE_FED_RESPONSAVEL

func importEmpresas(ctx context.Context, db *sql.DB, r io.Reader) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	st, err := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO rfb_empresas
		 (CNPJ_BASICO,RAZAO_SOCIAL,NATUREZA_JURIDICA,QUALIFICACAO_RESPONSAVEL,CAPITAL_SOCIAL,PORTE_EMPRESA,ENTE_FED_RESPONSAVEL)
		 VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	defer st.Close()

	cr := newRFBCSVReader(r)
	var count int64
	for {
		if ctx.Err() != nil {
			tx.Rollback()
			return count, ctx.Err()
		}
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("[rfb/empresas] linha %d ignorada: %v", count+1, err)
			continue
		}
		if len(rec) < 7 {
			continue
		}
		if _, err := st.ExecContext(ctx, col(rec, 0), col(rec, 1), col(rec, 2),
			col(rec, 3), col(rec, 4), col(rec, 5), col(rec, 6)); err != nil {
			log.Printf("[rfb/empresas] insert erro: %v", err)
			continue
		}
		count++
		if count%100_000 == 0 {
			log.Printf("[rfb/empresas] %d linhas...", count)
		}
	}
	return count, tx.Commit()
}

// 29–30 colunas conforme schema.

func importEstabelecimentos(ctx context.Context, db *sql.DB, r io.Reader) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	st, err := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO rfb_estabelecimentos
		 (CNPJ_BASICO,CNPJ_ORDEM,CNPJ_DV,IDENTIFICADOR_MATRIZ_FILIAL,NOME_FANTASIA,
		  SITUACAO_CADASTRAL,DATA_SITUACAO_CADASTRAL,MOTIVO_SITUACAO_CADASTRAL,
		  NOME_CIDADE_EXTERIOR,PAIS,DATA_INICIO_ATIVIDADE,CNAE_FISCAL_PRINCIPAL,
		  CNAE_FISCAL_SECUNDARIA,TIPO_LOGRADOURO,LOGRADOURO,NUMERO,COMPLEMENTO,
		  BAIRRO,CEP,UF,MUNICIPIO,DDD_1,TELEFONE_1,DDD_2,TELEFONE_2,
		  DDD_FAX,FAX,CORREIO_ELETRONICO,SITUACAO_ESPECIAL,DATA_SITUACAO_ESPECIAL)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	defer st.Close()

	cr := newRFBCSVReader(r)
	var count int64
	for {
		if ctx.Err() != nil {
			tx.Rollback()
			return count, ctx.Err()
		}
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("[rfb/estab] linha ignorada: %v", err)
			continue
		}
		if len(rec) < 29 {
			continue
		}
		if _, err := st.ExecContext(ctx,
			col(rec, 0), col(rec, 1), col(rec, 2), col(rec, 3), col(rec, 4),
			col(rec, 5), col(rec, 6), col(rec, 7), col(rec, 8), col(rec, 9),
			col(rec, 10), col(rec, 11), col(rec, 12), col(rec, 13), col(rec, 14),
			col(rec, 15), col(rec, 16), col(rec, 17), col(rec, 18), col(rec, 19),
			col(rec, 20), col(rec, 21), col(rec, 22), col(rec, 23), col(rec, 24),
			col(rec, 25), col(rec, 26), col(rec, 27), col(rec, 28), colOpt(rec, 29),
		); err != nil {
			log.Printf("[rfb/estab] insert erro: %v", err)
			continue
		}
		count++
		if count%100_000 == 0 {
			log.Printf("[rfb/estab] %d linhas...", count)
		}
	}
	return count, tx.Commit()
}

// Colunas: CNPJ_BASICO, IDENTIFICADOR_SOCIO, NOME_SOCIO_RAZAO_SOCIAL,
//          CNPJ_CPF_SOCIO, QUALIFICACAO_SOCIO, DATA_ENTRADA_SOCIEDADE,
//          PAIS, REPRESENTANTE_LEGAL, NOME_REPRESENTANTE,
//          QUALIF_REPRESENTANTE_LEGAL, FAIXA_ETARIA

func importSocios(ctx context.Context, db *sql.DB, r io.Reader) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	st, err := tx.PrepareContext(ctx,
		`INSERT INTO rfb_socios
		 (CNPJ_BASICO,IDENTIFICADOR_SOCIO,NOME_SOCIO_RAZAO_SOCIAL,CNPJ_CPF_SOCIO,
		  QUALIFICACAO_SOCIO,DATA_ENTRADA_SOCIEDADE,PAIS,REPRESENTANTE_LEGAL,
		  NOME_REPRESENTANTE,QUALIF_REPRESENTANTE_LEGAL,FAIXA_ETARIA)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	defer st.Close()

	cr := newRFBCSVReader(r)
	var count int64
	for {
		if ctx.Err() != nil {
			tx.Rollback()
			return count, ctx.Err()
		}
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("[rfb/socios] linha ignorada: %v", err)
			continue
		}
		if len(rec) < 11 {
			continue
		}
		if _, err := st.ExecContext(ctx,
			col(rec, 0), col(rec, 1), col(rec, 2), col(rec, 3), col(rec, 4),
			col(rec, 5), col(rec, 6), col(rec, 7), col(rec, 8), col(rec, 9), col(rec, 10),
		); err != nil {
			log.Printf("[rfb/socios] insert erro: %v", err)
			continue
		}
		count++
		if count%100_000 == 0 {
			log.Printf("[rfb/socios] %d linhas...", count)
		}
	}
	return count, tx.Commit()
}

var rfbSimplesTables = map[string]string{
	"cnaes":         "rfb_cnaes",
	"municipios":    "rfb_municipios",
	"naturezas":     "rfb_naturezas",
	"qualificacoes": "rfb_qualificacoes",
	"motivos":       "rfb_motivos",
	"paises":        "rfb_paises",
}

func importSimples(ctx context.Context, db *sql.DB, r io.Reader) (int64, error) {
	return 0, fmt.Errorf("rfb: importSimples chamado sem tabela definida — erro interno")
}

func init() {
	for ft, tbl := range rfbSimplesTables {
		ft, tbl := ft, tbl
		rfbImporters[ft] = func(ctx context.Context, db *sql.DB, r io.Reader) (int64, error) {
			return importSimplesTable(ctx, db, r, tbl)
		}
	}
}

func importSimplesTable(ctx context.Context, db *sql.DB, r io.Reader, table string) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	q := fmt.Sprintf(`INSERT OR REPLACE INTO %s (CODIGO,DESCRICAO) VALUES (?,?)`, table)
	st, err := tx.PrepareContext(ctx, q)
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	defer st.Close()

	cr := newRFBCSVReader(r)
	var count int64
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(rec) < 2 {
			continue
		}
		if _, err := st.ExecContext(ctx, col(rec, 0), col(rec, 1)); err != nil {
			continue
		}
		count++
	}
	return count, tx.Commit()
}

func col(rec []string, i int) string {
	return strings.TrimSpace(rec[i])
}

func colOpt(rec []string, i int) string {
	if i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}
