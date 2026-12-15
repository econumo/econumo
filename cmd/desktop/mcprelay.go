package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	relayNotRunning    = "Econumo is not running. Open the Econumo app and try again."
	relayTimeout       = "Econumo did not answer in time."
	relayNoReply       = "Econumo answered HTTP 200 with no reply."
	relayTokenRejected = "Econumo rejected the token. Create a new one in Econumo: Settings, Profile, Connect an AI app."
	relayCloudMode     = "Econumo is not running on this computer. Choose On this computer to connect AI apps to local data."
)

// relay bridges newline-delimited JSON-RPC on stdio to the app's stateless
// Streamable HTTP /mcp endpoint, one POST per message.
func relay(ctx context.Context, in io.Reader, out io.Writer, endpoint, token string, client *http.Client) error {
	return relayDynamic(ctx, in, out, func() (string, error) { return endpoint, nil }, token, client)
}

// relayDynamic resolves the endpoint per message: Claude Desktop keeps the
// relay alive across app restarts, and the app may come back on another port,
// so the bearer token must never be sent to wherever the old port led.
func relayDynamic(ctx context.Context, in io.Reader, out io.Writer, endpoint func() (string, error), token string, client *http.Client) error {
	r := bufio.NewReader(in)
	st := &relayState{out: out}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		line, readErr := r.ReadBytes('\n')
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			wg.Add(1)
			// Clients pipeline requests: a slow tool call must not hold back
			// a ping or notifications/cancelled behind it.
			go func() {
				defer wg.Done()
				if err := relayOne(ctx, line, st, endpoint, token, client); err != nil {
					st.fail(err)
				}
			}()
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				wg.Wait()
				return st.firstErr()
			}
			return readErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

type relayState struct {
	mu       sync.Mutex
	out      io.Writer
	protocol string
	err      error
}

func (st *relayState) write(b []byte) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return writeLine(st.out, b)
}

func (st *relayState) version() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.protocol
}

func (st *relayState) setVersion(v string) {
	st.mu.Lock()
	st.protocol = v
	st.mu.Unlock()
}

func (st *relayState) fail(err error) {
	st.mu.Lock()
	if st.err == nil {
		st.err = err
	}
	st.mu.Unlock()
}

func (st *relayState) firstErr() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.err
}

func relayOne(ctx context.Context, msg []byte, st *relayState, endpoint func() (string, error), token string, client *http.Client) error {
	var head struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	_ = json.Unmarshal(msg, &head)
	hasID := len(head.ID) > 0 && string(head.ID) != "null"

	fail := func(message string) error {
		if !hasID {
			return nil
		}
		return st.write(rpcError(head.ID, message))
	}

	url, err := endpoint()
	if errors.Is(err, errCloudMode) {
		return fail(relayCloudMode)
	}
	if err != nil {
		return fail(relayNotRunning)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(msg))
	if err != nil {
		return fail(err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if v := st.version(); v != "" {
		req.Header.Set("MCP-Protocol-Version", v)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fmt.Fprintln(os.Stderr, "econumo mcp:", sanitizeErr(err))
		var ne net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
			return fail(relayTimeout)
		}
		return fail(relayNotRunning)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fail(fmt.Sprintf("Econumo answered HTTP %d.", resp.StatusCode))
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return fail(relayTokenRejected)
	case resp.StatusCode == http.StatusAccepted:
		return nil
	case resp.StatusCode != http.StatusOK:
		return fail(fmt.Sprintf("Econumo answered HTTP %d.", resp.StatusCode))
	}

	answered := false
	for _, reply := range replyLines(resp.Header.Get("Content-Type"), body) {
		if head.Method == "initialize" {
			var res struct {
				Result struct {
					ProtocolVersion string `json:"protocolVersion"`
				} `json:"result"`
			}
			if json.Unmarshal(reply, &res) == nil && res.Result.ProtocolVersion != "" {
				st.setVersion(res.Result.ProtocolVersion)
			}
		}
		if hasID {
			var rid struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(reply, &rid) == nil && bytes.Equal(compactJSON(rid.ID), compactJSON(head.ID)) {
				answered = true
			}
		}
		if err := st.write(reply); err != nil {
			return err
		}
	}
	if !answered {
		return fail(relayNoReply)
	}
	return nil
}

// replyLines yields one protocol line per JSON-RPC message, unwrapping an SSE
// body in case a server answers with a stream despite JSON-response mode.
func replyLines(contentType string, body []byte) [][]byte {
	if !strings.HasPrefix(contentType, "text/event-stream") {
		body = compactJSON(bytes.TrimSpace(body))
		if len(body) == 0 {
			return nil
		}
		return [][]byte{body}
	}
	var lines [][]byte
	for _, l := range bytes.Split(body, []byte("\n")) {
		if data, ok := bytes.CutPrefix(bytes.TrimRight(l, "\r"), []byte("data:")); ok {
			if data = compactJSON(bytes.TrimSpace(data)); len(data) > 0 {
				lines = append(lines, data)
			}
		}
	}
	return lines
}

// compactJSON keeps a multi-line body from breaking the one-message-per-line framing.
func compactJSON(b []byte) []byte {
	var buf bytes.Buffer
	if json.Compact(&buf, b) != nil {
		return b
	}
	return buf.Bytes()
}

func rpcError(id json.RawMessage, message string) []byte {
	b, _ := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{JSONRPC: "2.0", ID: id, Error: struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{-32000, message}})
	return b
}

func writeLine(out io.Writer, b []byte) error {
	_, err := out.Write(append(append([]byte(nil), b...), '\n'))
	return err
}

// sanitizeErr drops the URL from a transport error; the token never reaches
// it, but the line is for a log a user may paste.
func sanitizeErr(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) && ue.Unwrap() != nil {
		return ue.Unwrap().Error()
	}
	return err.Error()
}

var (
	errAppNotRunning = errors.New("econumo is not running")
	errCloudMode     = errors.New("econumo is using Econumo Cloud")
)

// appEndpoint requires the instance lock and then the listening file, in that
// order: the lock alone is held through startup (backup, migrations, bind),
// when the saved port may still belong to another local process, and a
// listening file left by a crash is stale unless a running app holds the lock.
// The saved port file is never used. A running app with no listening file
// whose saved location is Cloud has no local server to relay to.
func appEndpoint(dir string) (string, error) {
	running, err := appRunning(dir)
	if err != nil {
		return "", err
	}
	if !running {
		return "", errAppNotRunning
	}
	port, err := readListening(dir)
	if err != nil {
		if l, ok, _ := loadLocation(dir); ok && l == locationCloud {
			return "", errCloudMode
		}
		return "", err
	}
	return "http://127.0.0.1:" + port + "/mcp", nil
}

func runMCP() int {
	token := os.Getenv("ECONUMO_TOKEN")
	if token == "" {
		fmt.Fprintln(os.Stderr, "ECONUMO_TOKEN is not set. Create a token in Econumo: Settings, Profile, Connect an AI app.")
		return 2
	}
	endpoint := func() (string, error) {
		dir, err := dataDir()
		if err != nil {
			return "", err
		}
		return appEndpoint(dir)
	}
	client := &http.Client{Timeout: 60 * time.Second}
	if err := relayDynamic(context.Background(), os.Stdin, os.Stdout, endpoint, token, client); err != nil {
		fmt.Fprintln(os.Stderr, "econumo mcp:", err)
		return 1
	}
	return 0
}
