//go:build !allinone

package web

import "io/fs"

// DistFS returns nil when built without the allinone build tag.
func DistFS() (fs.FS, error) {
	return nil, nil
}
