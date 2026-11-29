// Package icons embeds the icon catalogue (Material Symbols ligature names)
// shared by the SPA (via a Vite JSON import) and the Go binary. The embed
// directive must live in this directory: go:embed cannot reference parent paths.
package icons

import (
	_ "embed"
	"encoding/json"
)

//go:embed icons.json
var raw []byte

//go:embed descriptions.json
var rawDescriptions []byte

var Names = func() []string {
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		panic("icons: malformed icons.json: " + err.Error())
	}
	return names
}()

var Descriptions = func() map[string]string {
	var d map[string]string
	if err := json.Unmarshal(rawDescriptions, &d); err != nil {
		panic("icons: malformed descriptions.json: " + err.Error())
	}
	return d
}()
