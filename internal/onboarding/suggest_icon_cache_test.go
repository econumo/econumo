package onboarding

import (
	"testing"

	"github.com/econumo/econumo/internal/infra/ai"
)

func TestIconCache_EvictsTheLeastRecentlyUsed(t *testing.T) {
	c := newIconCache(2)
	c.put("a", ai.Answer{Choice: "home"})
	c.put("b", ai.Answer{})
	if _, ok := c.get("a"); !ok {
		t.Fatal("a missing")
	}
	c.put("c", ai.Answer{Choice: "star"})
	if _, ok := c.get("b"); ok {
		t.Fatal("b should have been evicted")
	}
	if a, ok := c.get("a"); !ok || a.Choice != "home" {
		t.Fatalf("a = %+v %v", a, ok)
	}
	if a, ok := c.get("c"); !ok || a.Choice != "star" {
		t.Fatalf("c = %+v %v", a, ok)
	}
}
