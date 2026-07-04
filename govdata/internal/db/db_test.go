package db

import (
	"testing"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	database, err := Open(t.TempDir() + "/govdata-test.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func TestOpenCreatesSchema(t *testing.T) {
	database := openTestDB(t)

	rows, err := database.QueryReadOnly(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'rfb_empresas'`)
	if err != nil {
		t.Fatalf("QueryReadOnly: %v", err)
	}
	defer rows.Close()

	if !rows.Next() {
		t.Fatal("expected rfb_empresas table to exist")
	}
}

func TestQueryReadOnlyAllowsReadStatements(t *testing.T) {
	database := openTestDB(t)

	for _, query := range []string{
		"SELECT 1",
		" select 1",
		"WITH x AS (SELECT 1 AS n) SELECT n FROM x",
		"EXPLAIN SELECT 1",
	} {
		rows, err := database.QueryReadOnly(query)
		if err != nil {
			t.Fatalf("expected query to be accepted: %q: %v", query, err)
		}
		rows.Close()
	}
}

func TestQueryReadOnlyBlocksWritesAndChainedStatements(t *testing.T) {
	database := openTestDB(t)

	for _, query := range []string{
		"",
		"DROP TABLE rfb_empresas",
		"INSERT INTO rfb_empresas (CNPJ_BASICO) VALUES ('00000000')",
		"SELECT 1; DROP TABLE rfb_empresas",
	} {
		if rows, err := database.QueryReadOnly(query); err == nil {
			rows.Close()
			t.Fatalf("expected query to be blocked: %q", query)
		}
	}
}
