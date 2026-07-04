// rfb_import: importa arquivos ZIP/CSV da Receita Federal para o govdata.db.
//
// Uso:
//   rfb_import -db govdata.db -file Cnaes.zip -type cnaes
//   rfb_import -db govdata.db -dir ./rfb-data   (detecta tipos automaticamente)
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tcc-dados-publicos/govdata/internal/collectors"
	"tcc-dados-publicos/govdata/internal/db"
)

func main() {
	dbPath := flag.String("db", "./govdata.db", "caminho do arquivo SQLite")
	file := flag.String("file", "", "arquivo ZIP ou CSV para importar")
	dir := flag.String("dir", "", "diretório contendo múltiplos arquivos para importar")
	ftype := flag.String("type", "", "tipo: empresas|estabelecimentos|socios|cnaes|municipios|naturezas|qualificacoes|motivos|paises")
	timeout := flag.Int("timeout", 600, "timeout em segundos")
	flag.Parse()

	log.SetFlags(log.Ltime | log.Lshortfile)

	database, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("abrir banco: %v", err)
	}
	defer database.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeout)*time.Second)
	defer cancel()

	if *dir != "" {
		runDir(ctx, database, *dir)
		return
	}
	if *file != "" {
		runFile(ctx, database, *file, *ftype)
		return
	}
	fmt.Fprintln(os.Stderr, "Uso: rfb_import -db govdata.db -file arquivo.zip [-type tipo]")
	fmt.Fprintln(os.Stderr, "      rfb_import -db govdata.db -dir ./pasta-com-zips")
	os.Exit(1)
}

func runFile(ctx context.Context, database *db.DB, path, ftype string) {
	result, err := collectors.ImportRFBFile(ctx, database.DB, path, ftype)
	if err != nil {
		log.Fatalf("[erro] %v", err)
	}
	fmt.Printf("OK  %-20s  tipo=%-18s  linhas=%d  tempo=%s\n",
		filepath.Base(result.FilePath), result.FileType, result.Inserted, result.Duration.Round(time.Millisecond))
}

func runDir(ctx context.Context, database *db.DB, dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Fatalf("ler diretório: %v", err)
	}

	// Ordem preferencial: tabelas auxiliares primeiro, depois principais
	order := []string{"cnaes", "municipios", "naturezas", "qualificacoes", "motivos", "paises", "empresas", "estabelecimentos", "socios"}
	byType := map[string][]string{}

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".zip" && ext != ".csv" {
			continue
		}
		ft := inferType(e.Name())
		if ft == "" {
			log.Printf("SKIP %s (tipo não reconhecido)", e.Name())
			continue
		}
		byType[ft] = append(byType[ft], filepath.Join(dir, e.Name()))
	}

	total := 0
	for _, ft := range order {
		for _, path := range byType[ft] {
			result, err := collectors.ImportRFBFile(ctx, database.DB, path, ft)
			if err != nil {
				log.Printf("[erro] %s: %v", filepath.Base(path), err)
				continue
			}
			fmt.Printf("OK  %-40s  tipo=%-18s  linhas=%d  tempo=%s\n",
				filepath.Base(result.FilePath), result.FileType, result.Inserted, result.Duration.Round(time.Millisecond))
			total++
		}
	}
	fmt.Printf("\n%d arquivo(s) importados.\n", total)
}

// inferType detecta o tipo RFB pelo nome do arquivo.
func inferType(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "empre"):
		return "empresas"
	case strings.Contains(n, "estabele"):
		return "estabelecimentos"
	case strings.Contains(n, "socio"):
		return "socios"
	case strings.Contains(n, "cnae"):
		return "cnaes"
	case strings.Contains(n, "munic"):
		return "municipios"
	case strings.Contains(n, "naturez"):
		return "naturezas"
	case strings.Contains(n, "qualific"):
		return "qualificacoes"
	case strings.Contains(n, "motiv"):
		return "motivos"
	case strings.Contains(n, "pais"):
		return "paises"
	}
	return ""
}
