// Package desktopweb embeds the desktop window's location chooser (dist/, the
// `pnpm build:desktop` output). A checkout without that build embeds only the
// committed placeholder, which FS reports as "no build".
package desktopweb

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the embedded chooser rooted at dist/ and whether a real build is
// present (a placeholder-only embed has no index.html).
func FS() (fs.FS, bool) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	_, err = fs.Stat(sub, "index.html")
	return sub, err == nil
}
