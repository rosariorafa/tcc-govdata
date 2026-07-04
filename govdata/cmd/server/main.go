// govdata-server é o servidor HTTP da govdata API centralizadora.
//
// Uso:
//
//	govdata-server [--addr :8080] [--db ./govdata.db]
package main

import (
	"flag"
	"log"

	"tcc-dados-publicos/govdata/internal/api"
	"tcc-dados-publicos/govdata/internal/db"
)

func main() {
	addr := flag.String("addr", ":8080", "endereço de escuta (host:port)")
	dbPath := flag.String("db", "./govdata.db", "caminho do arquivo SQLite")
	flag.Parse()

	database, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("FATAL: não foi possível abrir o banco de dados: %v", err)
	}
	defer database.Close()

	srv := api.New(database, *addr)
	log.Fatal(srv.ListenAndServe())
}
