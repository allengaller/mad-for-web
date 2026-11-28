// Package webfs embeds the reader assets (web/) into the pvc binary.
package webfs

import (
	"embed"
)

//go:embed all:web
var FS embed.FS
