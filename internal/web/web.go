// Package web holds the browser app that sits on top of the ledger API.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// FS serves index.html, app.js and app.css from the root.
var FS, _ = fs.Sub(files, "static")
