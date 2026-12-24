// Package menu is the restaurant's menu as data: items, sizes, topping tiers,
// toppings, the tax rate, the order limit and promo codes.
//
// Adding a size, a topping, a tier or a promo code is a change to menu.json
// and to nothing else (M1). The package checks the data is sound and refuses
// a menu that isn't (M4). It deliberately has no way to edit a menu.
package menu

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

//go:embed menu.json
var defaultJSON []byte

// Default is the restaurant's own menu, the one the service starts with.
func Default() (Menu, error) { return Parse(defaultJSON) }

// Menu is everything pricing needs. Money is whole cents, and rates are
// basis points, so 650 is 6.5%.
type Menu struct {
	TaxRateBP        int64     `json:"tax_rate_bp"`
	MaxSubtotalCents int64     `json:"max_subtotal_cents"`
	Items            []Item    `json:"items"`
	Tiers            []Tier    `json:"topping_tiers"`
	Toppings         []Topping `json:"toppings"`
	Promos           []Promo   `json:"promos"`
}

// Item is something on the menu. It has sizes, each with a base price, or it
// has one base price and no sizes (M3).
type Item struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseCents int64  `json:"-"`
	Sizes     []Size `json:"-"`
}

// MarshalJSON writes an item with its sizes or with its own price, never
// both, so a free item with no sizes still says its price is zero.
func (it Item) MarshalJSON() ([]byte, error) {
	type wire struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		BaseCents *int64 `json:"base_cents,omitempty"`
		Sizes     []Size `json:"sizes,omitempty"`
	}
	w := wire{ID: it.ID, Name: it.Name, Sizes: it.Sizes}
	if len(it.Sizes) == 0 {
		w.BaseCents = &it.BaseCents
	}
	return json.Marshal(w)
}

// Size is one size of an item, with its base price.
type Size struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseCents int64  `json:"base_cents"`
}

// Tier is a topping category. A topping costs the tier's rate times the
// base price of what it goes on.
type Tier struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	RateBP int64  `json:"rate_bp"`
}

// Topping names its tier.
type Topping struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Tier string `json:"tier"`
}

// Promo is a promo code as data: an optional condition, an effect and the
// codes it can't be combined with (D6).
type Promo struct {
	Code          string   `json:"code"`
	Condition     *Rule    `json:"condition,omitempty"`
	Effect        Rule     `json:"effect"`
	ConflictsWith []string `json:"conflicts_with,omitempty"`
}

// Rule is a kind and an amount. The kind names a function in Conditions or
// Effects, and the amount is that function's one setting.
type Rule struct {
	Kind   string `json:"kind"`
	Amount int64  `json:"amount"`
}

// Item finds an item by id.
func (m Menu) Item(id string) (Item, bool) {
	for _, it := range m.Items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

// Size finds one of an item's sizes by id.
func (it Item) Size(id string) (Size, bool) {
	for _, s := range it.Sizes {
		if s.ID == id {
			return s, true
		}
	}
	return Size{}, false
}

// Topping finds a topping by id, with its tier.
func (m Menu) Topping(id string) (Topping, Tier, bool) {
	for _, t := range m.Toppings {
		if t.ID == id {
			for _, tier := range m.Tiers {
				if tier.ID == t.Tier {
					return t, tier, true
				}
			}
		}
	}
	return Topping{}, Tier{}, false
}

// Code tidies a typed promo code: no spaces around it, all capitals (D5).
func Code(typed string) string { return strings.ToUpper(strings.TrimSpace(typed)) }

// Promo finds a promo by its code, however it was typed.
func (m Menu) Promo(typed string) (Promo, bool) {
	code := Code(typed)
	for _, p := range m.Promos {
		if p.Code == code {
			return p, true
		}
	}
	return Promo{}, false
}

// Conflict reports whether two codes can't be on one order. Either promo
// may be the one that names the other.
func (m Menu) Conflict(a, b string) bool {
	names := func(p Promo, other string) bool {
		for _, c := range p.ConflictsWith {
			if c == Code(other) {
				return true
			}
		}
		return false
	}
	pa, okA := m.Promo(a)
	pb, okB := m.Promo(b)
	return okA && okB && (names(pa, b) || names(pb, a))
}

// The most a menu may hold in any one number. It keeps every sum the pricing
// function does far inside what an int64 can hold.
const (
	maxCents  = 1_000_000_00 // $1,000,000.00
	maxRateBP = 10_000       // 100%
)

// Parse reads a menu from JSON and checks it. It returns every problem it
// finds in one error, each naming the row it's about.
func Parse(data []byte) (Menu, error) {
	// The first pass uses pointers, so a missing number can be told apart
	// from a zero. A 0% rate is valid. A rate that isn't there is not.
	var raw struct {
		TaxRateBP        *int64 `json:"tax_rate_bp"`
		MaxSubtotalCents *int64 `json:"max_subtotal_cents"`
		Items            []struct {
			ID        *string `json:"id"`
			Name      *string `json:"name"`
			BaseCents *int64  `json:"base_cents"`
			Sizes     []struct {
				ID        *string `json:"id"`
				Name      *string `json:"name"`
				BaseCents *int64  `json:"base_cents"`
			} `json:"sizes"`
		} `json:"items"`
		Tiers []struct {
			ID     *string `json:"id"`
			Name   *string `json:"name"`
			RateBP *int64  `json:"rate_bp"`
		} `json:"topping_tiers"`
		Toppings []struct {
			ID   *string `json:"id"`
			Name *string `json:"name"`
			Tier *string `json:"tier"`
		} `json:"toppings"`
		Promos []struct {
			Code          *string  `json:"code"`
			Condition     *rawRule `json:"condition"`
			Effect        *rawRule `json:"effect"`
			ConflictsWith []string `json:"conflicts_with"`
		} `json:"promos"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return Menu{}, fmt.Errorf("the menu can't be read: %w", err)
	}

	var problems []string
	bad := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	text := func(where string, s *string) string {
		if s == nil || strings.TrimSpace(*s) == "" {
			bad("%s is missing or empty", where)
			return ""
		}
		return *s
	}
	number := func(where string, n *int64, most int64) int64 {
		switch {
		case n == nil:
			bad("%s is missing", where)
		case *n < 0:
			bad("%s is negative", where)
		case *n > most:
			bad("%s is more than %d", where, most)
		default:
			return *n
		}
		return 0
	}
	seen := map[string]bool{}
	unique := func(kind, id string) {
		if id == "" {
			return
		}
		if seen[kind+"/"+id] {
			bad("%s %q is there twice", kind, id)
		}
		seen[kind+"/"+id] = true
	}

	var m Menu
	m.TaxRateBP = number("tax_rate_bp", raw.TaxRateBP, maxRateBP)
	m.MaxSubtotalCents = number("max_subtotal_cents", raw.MaxSubtotalCents, maxCents)
	if raw.MaxSubtotalCents != nil && *raw.MaxSubtotalCents == 0 {
		bad("max_subtotal_cents is zero, so no order could be sent")
	}

	if len(raw.Items) == 0 {
		bad("the menu has no items")
	}
	for i, r := range raw.Items {
		where := fmt.Sprintf("items[%d]", i)
		it := Item{ID: text(where+".id", r.ID), Name: text(where+".name", r.Name)}
		unique("item", it.ID)
		switch {
		case len(r.Sizes) > 0 && r.BaseCents != nil:
			bad("%s has sizes and a price of its own. It can only have one", where)
		case len(r.Sizes) == 0 && r.BaseCents == nil:
			bad("%s has no sizes and no price", where)
		case r.BaseCents != nil:
			it.BaseCents = number(where+".base_cents", r.BaseCents, maxCents)
		}
		for j, rs := range r.Sizes {
			sw := fmt.Sprintf("%s.sizes[%d]", where, j)
			s := Size{ID: text(sw+".id", rs.ID), Name: text(sw+".name", rs.Name), BaseCents: number(sw+".base_cents", rs.BaseCents, maxCents)}
			unique("size of "+it.ID, s.ID)
			it.Sizes = append(it.Sizes, s)
		}
		m.Items = append(m.Items, it)
	}

	for i, r := range raw.Tiers {
		where := fmt.Sprintf("topping_tiers[%d]", i)
		t := Tier{ID: text(where+".id", r.ID), Name: text(where+".name", r.Name), RateBP: number(where+".rate_bp", r.RateBP, maxRateBP)}
		unique("topping tier", t.ID)
		m.Tiers = append(m.Tiers, t)
	}
	for i, r := range raw.Toppings {
		where := fmt.Sprintf("toppings[%d]", i)
		t := Topping{ID: text(where+".id", r.ID), Name: text(where+".name", r.Name), Tier: text(where+".tier", r.Tier)}
		unique("topping", t.ID)
		if t.Tier != "" && !seen["topping tier/"+t.Tier] {
			bad("%s names the tier %q, which isn't there", where, t.Tier)
		}
		m.Toppings = append(m.Toppings, t)
	}

	rule := func(where string, r *rawRule, kinds map[string]bool) Rule {
		kind := text(where+".kind", r.Kind)
		if kind != "" && !kinds[kind] {
			bad("%s.kind is %q, which isn't a kind this program knows", where, kind)
		}
		return Rule{Kind: kind, Amount: number(where+".amount", r.Amount, maxCents)}
	}
	for i, r := range raw.Promos {
		where := fmt.Sprintf("promos[%d]", i)
		p := Promo{Code: text(where+".code", r.Code), ConflictsWith: r.ConflictsWith}
		if p.Code != Code(p.Code) {
			bad("%s.code is %q. Codes are capitals with no spaces around them", where, p.Code)
		}
		unique("promo", p.Code)
		if r.Condition != nil {
			c := rule(where+".condition", r.Condition, conditionKinds())
			p.Condition = &c
		}
		if r.Effect == nil {
			bad("%s.effect is missing", where)
		} else {
			p.Effect = rule(where+".effect", r.Effect, effectKinds())
			if p.Effect.Kind == "percent_off" && p.Effect.Amount > maxRateBP {
				bad("%s.effect takes more than 100%% off", where)
			}
		}
		m.Promos = append(m.Promos, p)
	}
	for i, p := range m.Promos {
		for _, other := range p.ConflictsWith {
			if !seen["promo/"+other] {
				bad("promos[%d] conflicts with %q, which isn't there", i, other)
			}
		}
	}

	if len(problems) > 0 {
		return Menu{}, errors.New("the menu has problems:\n  " + strings.Join(problems, "\n  "))
	}
	return m, nil
}

type rawRule struct {
	Kind   *string `json:"kind"`
	Amount *int64  `json:"amount"`
}
