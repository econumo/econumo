package main

import "fmt"

// startPage is the Windows shell's order after the WebView2 controller is
// ready, kept free of WebView2 types so it is tested on every platform: a
// window closed while it was being created loads nothing, and the page is
// never loaded unless the link rules and the WebView2 settings are in place.
// begin only starts the first page: it must not wait on the UI thread, so the
// first navigation may happen later, from a WebView2 completion handler.
func startPage(closeRequested func() bool, guard, settings, begin func() error) error {
	if closeRequested() {
		return nil
	}
	if err := guard(); err != nil {
		return fmt.Errorf("register the link rules: %w", err)
	}
	if err := settings(); err != nil {
		return fmt.Errorf("apply the WebView2 settings: %w", err)
	}
	if err := begin(); err != nil {
		return fmt.Errorf("start the page: %w", err)
	}
	return nil
}

// closeAction decides a WM_CLOSE: while WebView2 is being embedded the window
// must not be destroyed, because the WM_QUIT that follows would end edge's own
// message loop before the controller exists.
func closeAction(embedding bool) (destroy bool) {
	return !embedding
}
