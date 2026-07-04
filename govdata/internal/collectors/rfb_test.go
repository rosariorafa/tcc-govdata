package collectors

import (
	"archive/zip"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	govdb "tcc-dados-publicos/govdata/internal/db"
)

func openCollectorTestDB(t *testing.T) *govdb.DB {
	t.Helper()
	database, err := govdb.Open(filepath.Join(t.TempDir(), "govdata-test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func rfbFixture(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "rfb", name)
}

func countRows(t *testing.T, db *sql.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestImportRFBFileImportsAllFixtureTypes(t *testing.T) {
	database := openCollectorTestDB(t)
	ctx := context.Background()

	cases := []struct {
		file     string
		fileType string
		table    string
	}{
		{"Empresas0.csv", "empresas", "rfb_empresas"},
		{"Estabelecimentos0.csv", "estabelecimentos", "rfb_estabelecimentos"},
		{"Socios0.csv", "socios", "rfb_socios"},
		{"Cnaes.csv", "cnaes", "rfb_cnaes"},
		{"Municipios.csv", "municipios", "rfb_municipios"},
		{"Naturezas.csv", "naturezas", "rfb_naturezas"},
		{"Qualificacoes.csv", "qualificacoes", "rfb_qualificacoes"},
		{"Motivos.csv", "motivos", "rfb_motivos"},
		{"Paises.csv", "paises", "rfb_paises"},
	}

	for _, tc := range cases {
		t.Run(tc.fileType, func(t *testing.T) {
			res, err := ImportRFBFile(ctx, database.DB, rfbFixture(t, tc.file), tc.fileType)
			if err != nil {
				t.Fatalf("ImportRFBFile: %v", err)
			}
			if res.Inserted == 0 {
				t.Fatalf("expected inserted rows for %s", tc.fileType)
			}
			if got := countRows(t, database.DB, tc.table); got == 0 {
				t.Fatalf("expected rows in %s", tc.table)
			}
		})
	}
}

func TestImportRFBFileInfersTypeAndReadsZip(t *testing.T) {
	database := openCollectorTestDB(t)
	zipPath := filepath.Join(t.TempDir(), "Empresas0.zip")
	writeZipFromFixture(t, zipPath, rfbFixture(t, "Empresas0.csv"))

	res, err := ImportRFBFile(context.Background(), database.DB, zipPath, "")
	if err != nil {
		t.Fatalf("ImportRFBFile: %v", err)
	}
	if res.FileType != "empresas" {
		t.Fatalf("expected inferred type empresas, got %q", res.FileType)
	}
	if res.Inserted == 0 {
		t.Fatal("expected inserted rows")
	}
}

func TestImportRFBFileRejectsUnknownType(t *testing.T) {
	database := openCollectorTestDB(t)
	_, err := ImportRFBFile(context.Background(), database.DB, rfbFixture(t, "Empresas0.csv"), "unknown")
	if err == nil {
		t.Fatal("expected unknown file type error")
	}
}

func writeZipFromFixture(t *testing.T, zipPath, fixturePath string) {
	t.Helper()
	input, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	out, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer out.Close()

	zw := zip.NewWriter(out)
	w, err := zw.Create(filepath.Base(fixturePath))
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := w.Write(input); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
}
