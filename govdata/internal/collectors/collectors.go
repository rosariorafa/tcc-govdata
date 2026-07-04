// Package collectors contém coletores de dados para cada fonte governamental.
package collectors

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"
)

// ─── BCB SGS ─────────────────────────────────────────────────────────────────

const bcbBase = "https://api.bcb.gov.br/dados/serie/bcdata.sgs.%d/dados?formato=json"

// BCBValor representa um valor retornado pela API do BCB SGS.
type BCBValor struct {
	Data  string `json:"data"`
	Valor string `json:"valor"`
}

// FetchBCBSeries busca os valores de uma série do BCB SGS e persiste no banco.
func FetchBCBSeries(ctx context.Context, db *sql.DB, codigo int, nome, unidade, freq, fonte string) error {
	url := fmt.Sprintf(bcbBase, codigo)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("bcb fetch serie %d: %w", codigo, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bcb serie %d: status %d", codigo, resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("bcb leitura serie %d: %w", codigo, err)
	}

	var valores []BCBValor
	if err := json.Unmarshal(body, &valores); err != nil {
		return fmt.Errorf("bcb parse serie %d: %w", codigo, err)
	}

	codigoStr := strconv.Itoa(codigo)
	now := time.Now().Format(time.RFC3339)

	// Upsert metadado da série
	_, err = db.ExecContext(ctx,
		`INSERT INTO bcb_series (codigo,nome,unidade,frequencia,fonte,coletado_em)
		 VALUES (?,?,?,?,?,?)
		 ON CONFLICT(codigo) DO UPDATE SET nome=excluded.nome,
		   unidade=excluded.unidade, frequencia=excluded.frequencia,
		   fonte=excluded.fonte, coletado_em=excluded.coletado_em`,
		codigoStr, nome, unidade, freq, fonte, now)
	if err != nil {
		return fmt.Errorf("bcb upsert serie %d: %w", codigo, err)
	}

	// Inserir valores em batch
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO bcb_valores (serie_codigo,data,valor) VALUES (?,?,?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	for _, v := range valores {
		val, _ := strconv.ParseFloat(v.Valor, 64)
		if _, err := stmt.ExecContext(ctx, codigoStr, v.Data, val); err != nil {
			tx.Rollback()
			return fmt.Errorf("bcb insert valor: %w", err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[bcb] série %d (%s): %d valores coletados", codigo, nome, len(valores))
	return nil
}

// ─── IPEA ────────────────────────────────────────────────────────────────────

const (
	ipeaBase = "https://ipeadata.gov.br/api/odata4/"
	// Nota: $select com muitos campos causa HTTP 500; usar sem $select com $top menor
	ipeaTopMeta = ipeaBase + "Metadados?$top=100"
	ipeaTopTema = ipeaBase + "Temas?$top=500"
)

type ipeaMetaResp struct {
	Value []IPEASerie `json:"value"`
}

// IPEASerie representa metadados de uma série IPEA.
type IPEASerie struct {
	SERCODIGO      string `json:"SERCODIGO"`
	SERNOME        string `json:"SERNOME"`
	BASNOME        string `json:"BASNOME"`
	FNTSIGLA       string `json:"FNTSIGLA"`
	PERNOME        string `json:"PERNOME"`
	UNINOME        string `json:"UNINOME"`
	MULNOME        string `json:"MULNOME"`
	SERSTATUS      string `json:"SERSTATUS"`
	TEMCODIGO      int    `json:"TEMCODIGO"`
	PAICODIGO      string `json:"PAICODIGO"`
	SERNUMERICA    bool   `json:"SERNUMERICA"`
	SERATUALIZACAO string `json:"SERATUALIZACAO"`
}

type ipeaTemaResp struct {
	Value []IPEATema `json:"value"`
}

// IPEATema representa um tema do IPEA.
type IPEATema struct {
	TEMCODIGO int    `json:"TEMCODIGO"`
	TEMNOME   string `json:"TEMNOME"`
	TEMCODPAI int    `json:"TEMCODPAI"`
}

// FetchIPEATemas coleta a tabela de temas do IPEA.
func FetchIPEATemas(ctx context.Context, db *sql.DB) error {
	data, err := getJSON(ctx, ipeaTopTema)
	if err != nil {
		return fmt.Errorf("ipea temas: %w", err)
	}
	var resp ipeaTemaResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("ipea parse temas: %w", err)
	}
	now := time.Now().Format(time.RFC3339)
	tx, _ := db.BeginTx(ctx, nil)
	st, _ := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO ipea_temas (TEMCODIGO,TEMNOME,TEMCODPAI,coletado_em) VALUES (?,?,?,?)`)
	for _, t := range resp.Value {
		st.ExecContext(ctx, t.TEMCODIGO, t.TEMNOME, t.TEMCODPAI, now)
	}
	st.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[ipea] %d temas coletados", len(resp.Value))
	return nil
}

// FetchIPEAMetadados coleta metadados das séries do IPEA (paginado via $skip).
// Nota: a API IPEA OData não retorna @odata.nextLink; usa-se $skip manual.
func FetchIPEAMetadados(ctx context.Context, db *sql.DB) error {
	const pageSize = 100
	skip := 0
	total := 0
	for {
		url := fmt.Sprintf("%s&$skip=%d", ipeaTopMeta, skip)
		data, err := getJSON(ctx, url)
		if err != nil {
			return fmt.Errorf("ipea metadados: %w", err)
		}
		var resp struct {
			Value []IPEASerie `json:"value"`
		}
		if err := json.Unmarshal(data, &resp); err != nil {
			return fmt.Errorf("ipea parse meta: %w", err)
		}
		if len(resp.Value) == 0 {
			break
		}
		now := time.Now().Format(time.RFC3339)
		tx, _ := db.BeginTx(ctx, nil)
		st, _ := tx.PrepareContext(ctx,
			`INSERT OR REPLACE INTO ipea_series
			 (SERCODIGO,SERNOME,BASNOME,FNTSIGLA,PERNOME,UNINOME,MULNOME,SERSTATUS,TEMCODIGO,PAICODIGO,SERNUMERICA,SERATUALIZACAO,coletado_em)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		for _, s := range resp.Value {
			num := 0
			if s.SERNUMERICA {
				num = 1
			}
			st.ExecContext(ctx, s.SERCODIGO, s.SERNOME, s.BASNOME, s.FNTSIGLA,
				s.PERNOME, s.UNINOME, s.MULNOME, s.SERSTATUS, s.TEMCODIGO,
				s.PAICODIGO, num, s.SERATUALIZACAO, now)
		}
		st.Close()
		tx.Commit()
		total += len(resp.Value)
		skip += pageSize
		log.Printf("[ipea] metadados: %d séries coletadas até agora...", total)
		if len(resp.Value) < pageSize {
			break
		}
	}
	log.Printf("[ipea] %d séries coletadas (total)", total)
	return nil
}

// FetchIPEAValores coleta os valores de uma série IPEA específica.
func FetchIPEAValores(ctx context.Context, db *sql.DB, serCodigo string) error {
	url := fmt.Sprintf("%sMetadados('%s')/Valores", ipeaBase, serCodigo)
	type Val struct {
		SERCODIGO string  `json:"SERCODIGO"`
		TERCODIGO string  `json:"TERCODIGO"`
		VALDATA   string  `json:"VALDATA"`
		VALVALOR  float64 `json:"VALVALOR"`
	}
	data, err := getJSON(ctx, url)
	if err != nil {
		return fmt.Errorf("ipea valores %s: %w", serCodigo, err)
	}
	var resp struct {
		Value []Val `json:"value"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("ipea parse valores %s: %w", serCodigo, err)
	}
	tx, _ := db.BeginTx(ctx, nil)
	st, _ := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO ipea_valores (SERCODIGO,TERCODIGO,VALDATA,VALVALOR) VALUES (?,?,?,?)`)
	for _, v := range resp.Value {
		st.ExecContext(ctx, v.SERCODIGO, v.TERCODIGO, v.VALDATA, v.VALVALOR)
	}
	st.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[ipea] série %s: %d valores", serCodigo, len(resp.Value))
	return nil
}

// ─── IBGE ─────────────────────────────────────────────────────────────────────

const (
	ibgeLocalBase = "https://servicodados.ibge.gov.br/api/v1/localidades/"
	ibgeSidraBase = "https://servicodados.ibge.gov.br/api/v3/agregados/"
)

type ibgeEstado struct {
	ID     int    `json:"id"`
	Nome   string `json:"nome"`
	Sigla  string `json:"sigla"`
	Regiao struct {
		ID   int    `json:"id"`
		Nome string `json:"nome"`
	} `json:"regiao"`
}

type ibgeMunicipio struct {
	ID           int    `json:"id"`
	Nome         string `json:"nome"`
	Microrregiao struct {
		Mesorregiao struct {
			UF struct {
				Sigla  string `json:"sigla"`
				Regiao struct {
					Nome string `json:"nome"`
					ID   int    `json:"id"`
				} `json:"regiao"`
			} `json:"UF"`
		} `json:"mesorregiao"`
	} `json:"microrregiao"`
}

// FetchIBGELocalidades coleta estados e municípios do IBGE Localidades.
func FetchIBGELocalidades(ctx context.Context, db *sql.DB) error {
	// Estados
	data, err := getJSON(ctx, ibgeLocalBase+"estados")
	if err != nil {
		return fmt.Errorf("ibge estados: %w", err)
	}
	var estados []ibgeEstado
	if err := json.Unmarshal(data, &estados); err != nil {
		return fmt.Errorf("ibge parse estados: %w", err)
	}
	now := time.Now().Format(time.RFC3339)
	tx, _ := db.BeginTx(ctx, nil)
	st, _ := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO ibge_localidades (id,nome,sigla,nivel,regiao_id,regiao_nome,coletado_em)
		 VALUES (?,?,?,?,?,?,?)`)
	for _, e := range estados {
		st.ExecContext(ctx, e.ID, e.Nome, e.Sigla, "UF", e.Regiao.ID, e.Regiao.Nome, now)
	}
	st.Close()
	tx.Commit()

	// Municípios
	data, err = getJSON(ctx, ibgeLocalBase+"municipios")
	if err != nil {
		return fmt.Errorf("ibge municipios: %w", err)
	}
	var municipios []ibgeMunicipio
	if err := json.Unmarshal(data, &municipios); err != nil {
		return fmt.Errorf("ibge parse municipios: %w", err)
	}
	tx, _ = db.BeginTx(ctx, nil)
	st, _ = tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO ibge_localidades (id,nome,sigla,nivel,regiao_id,regiao_nome,coletado_em)
		 VALUES (?,?,?,?,?,?,?)`)
	for _, m := range municipios {
		uf := m.Microrregiao.Mesorregiao.UF
		st.ExecContext(ctx, m.ID, m.Nome, uf.Sigla, "municipio", uf.Regiao.ID, uf.Regiao.Nome, now)
	}
	st.Close()
	tx.Commit()

	log.Printf("[ibge] %d estados e %d municípios coletados", len(estados), len(municipios))
	return nil
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func getJSON(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
}
