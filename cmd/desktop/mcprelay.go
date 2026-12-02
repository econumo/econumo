package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	relayNotRunning    = "Econumo is not running. Open the Econumo app and try again."
	relayTokenRejected = "Econumo rejected the token. Create a new one in Econumo: Settings, Profile, Connect an AI app."
)

// relay bridges newline-delimited JSON-RPC on stdio to the app's stateless
// Streamable HTTP /mcp endpoint, one POST per message.
func relay(ctx context.Context, in io.Reader, out io.Writer, endpoint, token string, client *http.Client) error {
	r := bufio.NewReader(in)
	var protocol string
	for {
		line, readErr := r.ReadBytes('\n')
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			if err := relayOne(ctx, line, out, endpoint, token, client, &protocol); err != nil {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func relayOne(ctx context.Context, msg []byte, out io.Writer, endpoint, token string, client *http.Client, protocol *string) error {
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
		return writeLine(out, rpcError(head.ID, message))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(msg))
	if err != nil {
		return fail(err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if *protocol != "" {
		req.Header.Set("MCP-Protocol-Version", *protocol)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fmt.Fprintln(os.Stderr, "econumo mcp:", sanitizeErr(err))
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

	for _, reply := range replyLines(resp.Header.Get("Content-Type"), body) {
		if head.Method == "initialize" {
			var res struct {
				Result struct {
					ProtocolVersion string `json:"protocolVersion"`
				} `json:"result"`
			}
			if json.Unmarshal(reply, &res) == nil && res.Result.ProtocolVersion != "" {
				*protocol = res.Result.ProtocolVersion
			}
		}
		if err := writeLine(out, reply); err != nil {
			return err
		}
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

func runMCP() int {
	token := os.Getenv("ECONUMO_TOKEN")
	if token == "" {
		fmt.Fprintln(os.Stderr, "ECONUMO_TOKEN is not set. Create a token in Econumo: Settings, Profile, Connect an AI app.")
		return 2
	}
	endpoint := "http://127.0.0.1:0/mcp"
	if dir, err := dataDir(); err == nil {
		if port, err := readPort(dir); err == nil {
			endpoint = "http://127.0.0.1:" + port + "/mcp"
		}
	}
	client := &http.Client{Timeout: 60 * time.Second}
	if err := relay(context.Background(), os.Stdin, os.Stdout, endpoint, token, client); err != nil {
		fmt.Fprintln(os.Stderr, "econumo mcp:", err)
		return 1
	}
	return 0
}
