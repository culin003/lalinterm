// Package lalinterm embeds the compiled frontend and application assets.
package lalinterm

import _ "embed"

// AppIcon is the application icon embedded into the binary. It is used for
// window icons and the default about box on all supported platforms.
//
//go:embed build/appicon.png
var AppIcon []byte
