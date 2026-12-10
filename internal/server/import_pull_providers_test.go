package server

import (
	"testing"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
)

func TestImportPullProviders_PendingOnlyForBridges(t *testing.T) {
	cfg := config.Config{}
	cfg.ImportBridges = []model.ImportBridge{{ID: "example", Name: "Example", Origin: model.BridgeOrigin{Scheme: "http", Host: "bridge.test", Port: 8192}}}
	out := importPullProviders(cfg)
	if len(out) != 2 {
		t.Fatalf("providers = %d, want 2", len(out))
	}
	if out[0].name != "simplefin" || out[0].options.Pending {
		t.Fatalf("first provider = %q, Pending = %v", out[0].name, out[0].options.Pending)
	}
	if out[1].name != "bridge:example" || !out[1].options.Pending {
		t.Fatalf("second provider = %q, Pending = %v", out[1].name, out[1].options.Pending)
	}
}
