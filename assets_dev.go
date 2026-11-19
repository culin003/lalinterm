//go:build !production

// Package lalinterm serves the frontend build directory during development.
package lalinterm

import (
	"io/fs"
	"os"
)

// Assets contains the frontend files written by the Vite dev/build pipeline.
var Assets fs.FS = os.DirFS("frontend/dist")
