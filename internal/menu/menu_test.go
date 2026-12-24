package menu

import (
	"encoding/json"
	"strings"
	"testing"
)

// The brief's own numbers, read back from the data.
func TestDefault_P2_M1(t *testing.T) {
	m, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	pizza, ok := m.Item("pizza")
	if !ok {
		t.Fatal("no pizza on the menu")
	}
	for id, want := range map[string]int64{"small": 500, "medium": 700, "large": 1200} {
		if s, ok := pizza.Size(id); !ok || s.BaseCents != want {
			t.Errorf("%s is %d cents, want %d", id, s.BaseCents, want)
		}
	}
	tiers := map[string][]string{
		"basic":   {"pepperoni", "sausage", "extra-cheese", "onions", "black-olives", "green-peppers"},
		"premium": {"bacon", "chicken", "garlic", "artichoke-hearts", "sun-dried-tomatoes", "pineapple"},
	}
	rates := map[string]int64{"basic": 800, "premium": 1100}
	for tier, ids := range tiers {
		for _, id := range ids {
			_, got, ok := m.Topping(id)
			if !ok || got.ID != tier || got.RateBP != rates[tier] {
				t.Errorf("%s is in %q at %d, want %q at %d", id, got.ID, got.RateBP, tier, rates[tier])
			}
		}
	}
	if len(m.Toppings) != 12 {
		t.Errorf("%d toppings, want 12", len(m.Toppings))
	}
	if m.TaxRateBP != 650 {
		t.Errorf("tax is %d, want 650", m.TaxRateBP)
	}
	if m.MaxSubtotalCents != 100000 {
		t.Errorf("the limit is %d, want 100000", m.MaxSubtotalCents)
	}
	if _, ok := m.Item("calzone"); ok {
		t.Error("found a calzone")
	}
	if _, ok := pizza.Size("huge"); ok {
		t.Error("found a huge pizza")
	}
	if _, _, ok := m.Topping("anchovies"); ok {
		t.Error("found anchovies")
	}
}

func TestPromoLookup_D5(t *testing.T) {
	m, _ := Default()
	for _, typed := range []string{"SAVE5", "save5", "  Save5 "} {
		if p, ok := m.Promo(typed); !ok || p.Code != "SAVE5" {
			t.Errorf("%q wasn't found as SAVE5", typed)
		}
	}
	if _, ok := m.Promo("FREEPIZZA"); ok {
		t.Error("found a code that isn't there")
	}
}

func TestConflict_D3(t *testing.T) {
	m, _ := Default()
	if !m.Conflict("SAVE5", "ilovepizza") || !m.Conflict("ILOVEPIZZA", "SAVE5") {
		t.Error("SAVE5 and ILOVEPIZZA should conflict, whichever is first")
	}
	if m.Conflict("SAVE5", "NOPE") {
		t.Error("a code that isn't there can't conflict")
	}
	// Only one of the two has to name the other.
	m.Promos[0].ConflictsWith = nil
	if !m.Conflict("ILOVEPIZZA", "SAVE5") {
		t.Error("one side naming the other should be enough")
	}
}

func TestConditionsAndEffects_D1_D2(t *testing.T) {
	over := Conditions["subtotal_over"]
	if ok, _ := over(2000, 2000); ok {
		t.Error("exactly $20.00 shouldn't be over $20.00")
	}
	if ok, _ := over(2000, 2001); !ok {
		t.Error("$20.01 should be over $20.00")
	}
	if _, why := over(2000, 0); why != "needs an order over $20.00" {
		t.Errorf("why = %q", why)
	}
	if got := Effects["percent_off"](1000, 2866); got != 287 {
		t.Errorf("10%% of $28.66 = %d, want 287", got)
	}
	if got := Effects["amount_off"](500, 2866); got != 500 {
		t.Errorf("$5.00 off = %d, want 500", got)
	}
}

func TestDescribe(t *testing.T) {
	m, _ := Default()
	for code, want := range map[string]string{"ILOVEPIZZA": "10% off", "SAVE5": "$5.00 off"} {
		p, _ := m.Promo(code)
		if got := p.Describe(); got != want {
			t.Errorf("%s reads %q, want %q", code, got, want)
		}
	}
	for bp, want := range map[int64]string{650: "6.5%", 1000: "10%", 0: "0%", 825: "8.25%", 10000: "100%"} {
		if got := Percent(bp); got != want {
			t.Errorf("Percent(%d) = %q, want %q", bp, got, want)
		}
	}
}

// change parses the real menu as loose JSON, lets the test break one thing,
// and returns it as JSON again.
func change(t *testing.T, edit func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(defaultJSON, &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func row(m map[string]any, list string, i int) map[string]any {
	return m[list].([]any)[i].(map[string]any)
}

// Every way a menu can be bad stops it from loading, with a message that
// names what's wrong.
func TestParseRefusesABadMenu_M4(t *testing.T) {
	size := func(m map[string]any) map[string]any {
		return row(m, "items", 0)["sizes"].([]any)[0].(map[string]any)
	}
	cases := []struct {
		name string
		edit func(m map[string]any)
		want string
	}{
		{"missing tax rate", func(m map[string]any) { delete(m, "tax_rate_bp") }, "tax_rate_bp is missing"},
		{"null tax rate", func(m map[string]any) { m["tax_rate_bp"] = nil }, "tax_rate_bp is missing"},
		{"negative tax rate", func(m map[string]any) { m["tax_rate_bp"] = -1 }, "tax_rate_bp is negative"},
		{"tax over 100%", func(m map[string]any) { m["tax_rate_bp"] = 10001 }, "tax_rate_bp is more than"},
		{"tax as text", func(m map[string]any) { m["tax_rate_bp"] = "6.5%" }, "can't be read"},
		{"tax as a fraction", func(m map[string]any) { m["tax_rate_bp"] = 6.5 }, "can't be read"},
		{"missing limit", func(m map[string]any) { delete(m, "max_subtotal_cents") }, "max_subtotal_cents is missing"},
		{"zero limit", func(m map[string]any) { m["max_subtotal_cents"] = 0 }, "max_subtotal_cents is zero"},
		{"no items", func(m map[string]any) { m["items"] = []any{} }, "no items"},
		{"item with no id", func(m map[string]any) { delete(row(m, "items", 0), "id") }, "items[0].id is missing or empty"},
		{"item with an empty name", func(m map[string]any) { row(m, "items", 0)["name"] = "  " }, "items[0].name is missing or empty"},
		{"item with sizes and a price", func(m map[string]any) { row(m, "items", 0)["base_cents"] = 900 }, "sizes and a price of its own"},
		{"item with neither", func(m map[string]any) { delete(row(m, "items", 0), "sizes") }, "no sizes and no price"},
		{"item there twice", func(m map[string]any) { m["items"] = append(m["items"].([]any), row(m, "items", 0)) }, `item "pizza" is there twice`},
		{"size with no price", func(m map[string]any) { delete(size(m), "base_cents") }, "sizes[0].base_cents is missing"},
		{"size with a negative price", func(m map[string]any) { size(m)["base_cents"] = -500 }, "sizes[0].base_cents is negative"},
		{"size with a null name", func(m map[string]any) { size(m)["name"] = nil }, "sizes[0].name is missing or empty"},
		{"size there twice", func(m map[string]any) { size(m)["id"] = "medium" }, `"medium" is there twice`},
		{"tier with no rate", func(m map[string]any) { delete(row(m, "topping_tiers", 0), "rate_bp") }, "topping_tiers[0].rate_bp is missing"},
		{"tier with a negative rate", func(m map[string]any) { row(m, "topping_tiers", 0)["rate_bp"] = -800 }, "topping_tiers[0].rate_bp is negative"},
		{"topping in a tier that isn't there", func(m map[string]any) { row(m, "toppings", 0)["tier"] = "deluxe" }, `names the tier "deluxe"`},
		{"topping there twice", func(m map[string]any) { row(m, "toppings", 1)["id"] = "pepperoni" }, `topping "pepperoni" is there twice`},
		{"promo with no effect", func(m map[string]any) { delete(row(m, "promos", 0), "effect") }, "promos[0].effect is missing"},
		{"promo with an unknown effect", func(m map[string]any) {
			row(m, "promos", 0)["effect"] = map[string]any{"kind": "free_pizza", "amount": 1}
		}, `"free_pizza", which isn't a kind`},
		{"promo with an unknown condition", func(m map[string]any) {
			row(m, "promos", 0)["condition"] = map[string]any{"kind": "on_tuesdays", "amount": 1}
		}, `"on_tuesdays", which isn't a kind`},
		{"promo with no amount", func(m map[string]any) {
			row(m, "promos", 0)["effect"] = map[string]any{"kind": "percent_off"}
		}, "promos[0].effect.amount is missing"},
		{"promo over 100% off", func(m map[string]any) {
			row(m, "promos", 0)["effect"] = map[string]any{"kind": "percent_off", "amount": 10001}
		}, "more than 100% off"},
		{"promo in lower case", func(m map[string]any) { row(m, "promos", 0)["code"] = "ilovepizza" }, "Codes are capitals"},
		{"promo conflicting with nothing", func(m map[string]any) { row(m, "promos", 0)["conflicts_with"] = []any{"GHOST"} }, `conflicts with "GHOST"`},
		{"a field this program doesn't know", func(m map[string]any) { m["happy_hour"] = true }, "can't be read"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(change(t, c.edit))
			if err == nil {
				t.Fatal("the menu loaded")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %q, want it to say %q", err, c.want)
			}
		})
	}
	if _, err := Parse([]byte("not json")); err == nil {
		t.Error("text that isn't JSON loaded")
	}
}

// Every problem comes back at once, not only the first.
func TestParseListsEveryProblem_M4(t *testing.T) {
	_, err := Parse(change(t, func(m map[string]any) {
		delete(m, "tax_rate_bp")
		row(m, "topping_tiers", 0)["rate_bp"] = -1
		row(m, "toppings", 3)["name"] = ""
	}))
	if err == nil {
		t.Fatal("the menu loaded")
	}
	for _, want := range []string{"tax_rate_bp is missing", "rate_bp is negative", "toppings[3].name"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error doesn't mention %q:\n%s", want, err)
		}
	}
}

// Free toppings are a rate of 0%, and a free item is a price of zero.
// Neither is a missing value.
func TestParseAllowsZero_M4(t *testing.T) {
	m, err := Parse(change(t, func(m map[string]any) {
		row(m, "topping_tiers", 0)["rate_bp"] = 0
		m["tax_rate_bp"] = 0
		m["items"] = append(m["items"].([]any), map[string]any{"id": "water", "name": "water", "base_cents": 0})
	}))
	if err != nil {
		t.Fatal(err)
	}
	if m.Tiers[0].RateBP != 0 || m.TaxRateBP != 0 {
		t.Error("the zeros didn't survive")
	}
}

// An item with one price and no sizes is as valid as one with sizes.
func TestParseAllowsAnItemWithoutSizes_M3(t *testing.T) {
	m, err := Parse(change(t, func(m map[string]any) {
		m["items"] = append(m["items"].([]any), map[string]any{"id": "calzone", "name": "calzone", "base_cents": 900})
	}))
	if err != nil {
		t.Fatal(err)
	}
	calzone, ok := m.Item("calzone")
	if !ok || calzone.BaseCents != 900 || len(calzone.Sizes) != 0 {
		t.Errorf("calzone = %+v", calzone)
	}
}

// The service sends the menu as JSON and the builder reads it back.
func TestMenuSurvivesTheNetwork_M2(t *testing.T) {
	m, _ := Default()
	m.Items = append(m.Items, Item{ID: "water", Name: "water"}, Item{ID: "calzone", Name: "calzone", BaseCents: 900})
	wire, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(wire)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(back)
	if string(wire) != string(again) {
		t.Error("the menu changed on the way")
	}
}
