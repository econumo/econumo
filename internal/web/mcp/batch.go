package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxBatchMessages = 50

// limitBatch refuses an oversized JSON-RPC batch before any of it runs.
// Protocol versions up to 2025-03-26 (also assumed without a version header)
// must accept batches, and the SDK runs the calls of one concurrently and
// holds every answer in memory, so its 4 MiB body limit alone lets one request
// start tens of thousands of calls. The per-grant ceiling does not cover this:
// it counts tool calls only, and session and personal tokens have none.
func limitBatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Body == nil {
			next.ServeHTTP(w, r)
			return
		}
		body := http.MaxBytesReader(w, r.Body, sdk.DefaultMaxRequestBodyBytes)
		br := bufio.NewReader(body)
		// Only a body that opens with "{" is a single message for certain; the
		// SDK's JSON parser is not the one used here, so anything else has to
		// pass the count.
		if first, err := firstNonSpace(br); err != nil || first == '{' {
			r.Body = replayBody{br, body}
			next.ServeHTTP(w, r)
			return
		}
		raw, err := io.ReadAll(br)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, fmt.Sprintf("request body exceeds %d bytes", tooLarge.Limit), http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return
		}
		if err := checkBatch(raw); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		next.ServeHTTP(w, r)
	})
}

type replayBody struct {
	io.Reader
	io.Closer
}

func firstNonSpace(br *bufio.Reader) (byte, error) {
	for {
		b, err := br.ReadByte()
		if err != nil {
			return 0, err
		}
		switch b {
		case ' ', '\t', '\r', '\n':
		default:
			return b, br.UnreadByte()
		}
	}
}

// checkBatch stops at the first message over the limit, so a huge batch is
// not decoded to be refused.
func checkBatch(raw []byte) error {
	errMalformed := errors.New("malformed payload")
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return errMalformed
	}
	for n := 1; dec.More(); n++ {
		if n > maxBatchMessages {
			return fmt.Errorf("JSON-RPC batch exceeds %d messages", maxBatchMessages)
		}
		var msg json.RawMessage
		if err := dec.Decode(&msg); err != nil {
			return errMalformed
		}
	}
	if _, err := dec.Token(); err != nil {
		return errMalformed
	}
	return nil
}
