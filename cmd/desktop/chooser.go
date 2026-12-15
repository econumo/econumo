package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"
)

const chooserMissingPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Econumo</title></head>
<body><p>This build has no location chooser. Run pnpm build:desktop in web/ and build the app again.</p></body></html>
`

type chooserState struct {
	Current   location `json:"current"`
	View      view     `json:"view"`
	PortTaken bool     `json:"portTaken"`
}

// chooserServer serves the bundled location chooser and its state on a
// loopback port of its own, so the chooser is an origin the bridge can tell
// apart from the local app and Cloud.
type chooserServer struct {
	origin string
	url    string
	srv    *http.Server
}

func loopbackListen() (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:0")
}

// listenAvoiding binds with listen until the port is not avoid. The unwanted
// listener stays open until the next bind, so the OS cannot hand it out again.
func listenAvoiding(avoid string, listen func() (net.Listener, error)) (net.Listener, error) {
	var held []net.Listener
	defer func() {
		for _, l := range held {
			_ = l.Close()
		}
	}()
	for range 8 {
		l, err := listen()
		if err != nil {
			return nil, err
		}
		if _, port, _ := net.SplitHostPort(l.Addr().String()); avoid == "" || port != avoid {
			return l, nil
		}
		held = append(held, l)
	}
	return nil, errors.New("no loopback port other than the saved one")
}

func startChooserServer(listen func() (net.Listener, error), assets fs.FS, state func() chooserState) (*chooserServer, error) {
	ln, err := listen()
	if err != nil {
		return nil, err
	}
	host := ln.Addr().String()
	s := &chooserServer{origin: "http://" + host, url: "http://" + host + "/"}
	s.srv = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serveChooser(w, r, host, assets, state)
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

func serveChooser(w http.ResponseWriter, r *http.Request, host string, assets fs.FS, state func() chooserState) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	if r.Host != host {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch path := r.URL.Path; {
	case path == "/state.json":
		h.Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state())
	case assets == nil:
		if path != "/" && path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(chooserMissingPage))
	case path == "/":
		http.ServeFileFS(w, r, assets, "index.html")
	default:
		// Checked here because the file server drops Cache-Control from its
		// error responses, and it would list a directory.
		name := strings.TrimPrefix(path, "/")
		if !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		if fi, err := fs.Stat(assets, name); err != nil || fi.IsDir() {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, assets, name)
	}
}

func (s *chooserServer) close() {
	_ = s.srv.Close()
}
