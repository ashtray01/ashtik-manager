// Package webassets embeds the production frontend build.
package webassets

import "embed"

// Dist contains the Vite build output. A placeholder index.html is committed
// so `go build` works before the frontend is built; production images and
// release archives always contain the real build.
//
//go:embed all:dist
var Dist embed.FS
