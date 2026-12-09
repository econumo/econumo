package middleware

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// ExtendWriteDeadline moves this response's write deadline d from now, past
// the server's WriteTimeout, for a handler known to run long. Every wrapper in
// the chain must unwrap to the server's writer for it to take effect.
func ExtendWriteDeadline(w http.ResponseWriter, d time.Duration) {
	err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.Warn("could not extend the write deadline", "err_type", fmt.Sprintf("%T", err))
	}
}
