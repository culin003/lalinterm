//go:build production

// Package lalinterm embeds the built frontend assets for production builds.
package lalinterm

import (
	"embed"
	"io/fs"
)

//go:embed all:frontend/dist
var embeddedAssets embed.FS

// Assets contains the compiled frontend files baked into production binaries.
var Assets fs.FS = embeddedAssets
