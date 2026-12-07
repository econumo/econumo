package icons_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/econumo/econumo/icons"
)

func TestNames(t *testing.T) {
	if len(icons.Names) == 0 {
		t.Fatal("empty catalogue")
	}
	ligature := regexp.MustCompile(`^[a-z0-9_]+$`)
	seen := map[string]bool{}
	for _, n := range icons.Names {
		if !ligature.MatchString(n) {
			t.Errorf("%q is not a ligature name", n)
		}
		if seen[n] {
			t.Errorf("%q is listed twice", n)
		}
		seen[n] = true
	}
}

func TestCatalogueHasPlaceholderLast(t *testing.T) {
	if icons.Placeholder != "radio_button_unchecked" {
		t.Fatalf("Placeholder = %q", icons.Placeholder)
	}
	if len(icons.Names) != 256 || icons.Names[255] != icons.Placeholder {
		t.Fatalf("%d names, last %q; want 256 ending with the placeholder", len(icons.Names), icons.Names[len(icons.Names)-1])
	}
}

func TestAIChoicesExcludePlaceholder(t *testing.T) {
	if len(icons.AIChoices) != 255 {
		t.Fatalf("%d AI choices; the AI choice options hold at most 255", len(icons.AIChoices))
	}
	if !slices.Equal(icons.AIChoices, icons.Names[:255]) {
		t.Fatal("AI choices are not the catalogue minus the placeholder, in catalogue order")
	}
	if slices.Contains(icons.AIChoices, icons.Placeholder) {
		t.Fatal("the placeholder is an AI choice")
	}
}

func TestEveryAIChoiceHasADescription(t *testing.T) {
	choices := map[string]bool{}
	for _, n := range icons.AIChoices {
		choices[n] = true
		if icons.Descriptions[n] == "" {
			t.Errorf("%q has no description", n)
		}
	}
	for n := range icons.Descriptions {
		if !choices[n] {
			t.Errorf("description for %q, which is not an AI choice", n)
		}
	}
}

var rebalancedOut = []string{
	"sports_volleyball", "sports_baseball", "sports_cricket", "sports_rugby", "sports_hockey",
	"sports_football", "kitesurfing", "paragliding", "snowshoeing", "sledding", "roller_skating",
	"rowing", "kayaking", "scuba_diving", "skateboarding", "snowboarding", "ice_skating", "surfing",
	"sports_motorsports", "snowmobile", "sentiment_neutral", "sentiment_dissatisfied", "mood",
	"android", "battery_6_bar", "mouse", "print", "layers", "tag", "alarm", "signpost", "castle",
	"factory", "festival", "mic", "pest_control", "soup_kitchen",
}

var rebalancedIn = []string{
	"atm", "local_atm", "contactless", "add_card", "card_membership", "request_quote",
	"monetization_on", "attach_money", "universal_currency", "show_chart", "pie_chart", "send_money",
	"local_convenience_store", "storefront", "medication", "dentistry", "bakery_dining",
	"dinner_dining", "liquor", "work", "local_movies", "car_rental", "car_crash", "tire_repair",
	"electrical_services", "plumbing", "cleaning_services", "kitchen", "family_restroom",
	"content_cut", "stroller", "tv", "photo_camera", "gavel", "card_giftcard", "pool", "camping",
}

func TestRebalance(t *testing.T) {
	if len(rebalancedOut) != 37 || len(rebalancedIn) != 37 {
		t.Fatalf("out %d, in %d; want 37 each", len(rebalancedOut), len(rebalancedIn))
	}
	for _, n := range rebalancedOut {
		if slices.Contains(icons.Names, n) {
			t.Errorf("%q is still in the catalogue", n)
		}
	}
	for _, n := range rebalancedIn {
		if !slices.Contains(icons.AIChoices, n) {
			t.Errorf("%q is not an AI choice", n)
		}
	}
}

func TestIconNamesAreValidOptionKeys(t *testing.T) {
	key := regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	for _, n := range icons.Names {
		if !key.MatchString(n) {
			t.Errorf("%q is not a valid option key", n)
		}
	}
}

func TestNewMoneyIconsJoinTheMoneyGroup(t *testing.T) {
	money := []string{
		"atm", "local_atm", "contactless", "add_card", "card_membership", "request_quote",
		"monetization_on", "attach_money", "universal_currency", "show_chart", "pie_chart", "send_money",
	}
	at := slices.Index(icons.Names, "account_balance_wallet")
	if at < 0 || at+1+len(money) > len(icons.Names) || !slices.Equal(icons.Names[at+1:at+1+len(money)], money) {
		t.Fatalf("the new money icons do not follow account_balance_wallet: %v", icons.Names[at+1:min(at+1+len(money), len(icons.Names))])
	}
}
