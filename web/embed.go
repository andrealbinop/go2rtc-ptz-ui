package web

import "embed"

// Assets holds the embedded static frontend files.
//
//go:embed index.html styles.css app.js
var Assets embed.FS
