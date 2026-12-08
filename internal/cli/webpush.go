package cli

import (
	"fmt"
	"io"

	"github.com/econumo/econumo/internal/infra/webpush"
)

// WebPushKeyCommand needs no configuration or database, so the binaries run
// it before loading .env or setting up logging; it is listed with the others
// but never dispatched through Run's container.
const WebPushKeyCommand = "notify:webpush-key"

const webPushKeySummary = "Print a new web push (VAPID) key pair for ECONUMO_NOTIFY_WEBPUSH_KEY"

// RunWebPushKey prints a fresh key pair as two labelled lines and returns the
// process exit code.
func RunWebPushKey(stdout, stderr io.Writer) int {
	priv, pub, err := webpush.GenerateKey()
	if err != nil {
		fmt.Fprintln(stderr, "error: key generation failed")
		return 1
	}
	fmt.Fprintln(stdout, "Private key: "+priv)
	fmt.Fprintln(stdout, "Public key: "+pub)
	return 0
}
