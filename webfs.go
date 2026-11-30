// Package webfs embeds the reader assets (web/) into the mad binary.
package webfs

import (
	"embed"
)

//go:embed all:web
var FS embed.FS
