package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"

	"zynx-go/internal/api"
	"zynx-go/internal/config"
	"zynx-go/internal/store"
)

func main() {
	cfg := config.Load()
	dataDir := cfg.DataDir
	if dataDir == "" {
		// default: ./data next to executable cwd
		cwd, _ := os.Getwd()
		dataDir = filepath.Join(cwd, "data")
	}
	cfg.DataDir = dataDir
	cfg.DBFile = filepath.Join(dataDir, "db.json")
	st, err := store.New(cfg.DBFile)
	if err != nil { log.Fatal(err) }
	srv := api.New(cfg, st)
	addr := "127.0.0.1:" + cfg.Port
	log.Printf("%s (go) running at http://%s", cfg.SiteName, addr)
	log.Fatal(http.ListenAndServe(addr, srv.Handler()))
}
