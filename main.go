package main

import (
	"log"
	"os"
	"path/filepath"

	"a7c-browser/internal/server"
	"a7c-browser/internal/ui"
)

func main() {
	cache, err := os.UserCacheDir()
	if err != nil {
		log.Fatal(err)
	}
	if err := ui.Run(server.New(filepath.Join(cache, "a7c-browser"))); err != nil {
		log.Fatal(err)
	}
}
