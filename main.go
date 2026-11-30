package main

import (
	"log"
	"os"
	"path/filepath"

	"lightdesk/internal/server"
	"lightdesk/internal/ui"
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
