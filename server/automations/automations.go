// Package automations holds the automations that ship with the platform, as
// code, in portal-api's image (section What an automation is). Each file
// <key>.yaml of the folder shipped is zaentrum.<key>; portal-api loads them
// when it starts. None ships yet.
package automations

import (
	"embed"
	"io/fs"
)

//go:embed shipped
var files embed.FS

// Shipped is the folder of the platform's own.
func Shipped() fs.FS {
	out, err := fs.Sub(files, "shipped")
	if err != nil {
		panic(err) // the folder is embedded
	}
	return out
}
