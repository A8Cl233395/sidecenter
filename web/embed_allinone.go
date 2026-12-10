//go:build allinone

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

// DistFS returns the embedded web/dist filesystem for all-in-one builds.
func DistFS() (fs.FS, error) {
	return fs.Sub(distFS, "dist")
}
