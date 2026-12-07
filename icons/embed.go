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

// Placeholder is the empty ring every new category, envelope and account shows
// until someone picks an icon. It is in the catalogue so the picker offers it,
// but never an AI choice: an AI pick must be a real icon.
const Placeholder = "radio_button_unchecked"

var Names = func() []string {
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		panic("icons: malformed icons.json: " + err.Error())
	}
	return names
}()

// AIChoices are the icons an AI icon decision may pick: the catalogue minus
// the placeholder, in catalogue order. A choice question holds at most 255
// options.
var AIChoices = func() []string {
	out := make([]string, 0, len(Names))
	for _, n := range Names {
		if n != Placeholder {
			out = append(out, n)
		}
	}
	return out
}()

// Descriptions are keyed by AIChoices.
var Descriptions = func() map[string]string {
	var d map[string]string
	if err := json.Unmarshal(rawDescriptions, &d); err != nil {
		panic("icons: malformed descriptions.json: " + err.Error())
	}
	return d
}()
