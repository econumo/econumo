// Package version carries the build-stamped binary version. Release builds
// overwrite the defaults at link time:
//
//	go build -ldflags "-X github.com/econumo/econumo/internal/version.Version=v1.2.3 -X github.com/econumo/econumo/internal/version.Commit=<sha>"
package version

import "runtime/debug"

// Version is "dev" unless stamped by -ldflags at build time.
var Version = "dev"

// Commit is the source revision, stamped by -ldflags. Empty falls back to the
// revision the go toolchain records when it builds inside a git checkout.
var Commit = ""

// Analytics is "on" only in the builds GitHub CI publishes through ship (and
// a local ship-dist for the dev channel). Every other build (go run, demos,
// self-hosters building from source) sends no product analytics, so dev
// traffic never reaches the collector.
var Analytics = ""

// Channel is the desktop distribution channel stamped into cmd/desktop builds:
// "mas" (Mac App Store) or "msstore" (Microsoft Store). Anything else, empty
// included, is the direct download.
var Channel = ""

const (
	ChannelDirect  = "direct"
	ChannelMAS     = "mas"
	ChannelMSStore = "msstore"
)

func DesktopChannel() string {
	switch Channel {
	case ChannelMAS, ChannelMSStore:
		return Channel
	}
	return ChannelDirect
}

// StoreBuild is true for the builds a store ships and updates itself.
func StoreBuild() bool {
	return DesktopChannel() != ChannelDirect
}

func AnalyticsEnabled() bool {
	return Analytics == "on"
}

// Ref identifies the exact build, "" when unknown. Every dev build reports the
// same Version, so the SPA keys its caches on Version plus Ref: a dev deploy
// must not restore what an older build cached.
func Ref() string {
	if Commit != "" {
		return Commit
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return s.Value
		}
	}
	return ""
}
