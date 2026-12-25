package model_test

import (
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
)

func TestEBridgeProviderIDs(t *testing.T) {
	provider := model.EBridgeProvider("my-bank", "citybank")
	if provider != "ebridge:my-bank:citybank" {
		t.Fatalf("provider = %q", provider)
	}
	bridge, service, ok := model.EBridgeProviderIDs(provider)
	if !ok || bridge != "my-bank" || service != "citybank" {
		t.Fatalf("ids = %q %q %v", bridge, service, ok)
	}
	for _, bad := range []string{
		"", "simplefin", "bridge:x", "ebridge:x", "ebridge:x:", "ebridge::x", "ebridge:x:CityBank", "ebridge:x:a:b",
		"ebridge:X:a", "ebridge:x:a_b", "ebridge:x:" + strings.Repeat("a", 65),
	} {
		if _, _, ok := model.EBridgeProviderIDs(bad); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, ok := model.ImportBridgeProviderID(provider); ok {
		t.Error("a new bridge reads as one of today's")
	}
}
