package main

import (
	"embed"
	"io/fs"
	"itmo-sport/internal/itmonitor"
)

//go:embed frontend/dist
var assets embed.FS

func main() {
	web, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		panic(err)
	}
	itmonitor.Run(web)
}
