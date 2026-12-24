// Package pricing works out what an order costs. It has one function,
// Calculate, and both programs run it: the builder on every change, and the
// service on every order it's sent. The service's answer is the charge (P9).
//
// Calculate doesn't know the name of any size, topping or promo code. It
// reads rates, conditions and effects from the menu, so a new one is a
// change to the menu's data and not to this package (M1).
//
// It deliberately does no I/O and keeps no state, so the same menu and
// order always give the same price.
package pricing

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/money"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
)

// Price is every amount on an order, in whole cents, and anything that's
// wrong with it.
type Price struct {
	Lines         []Line  `json:"lines"`
	Promos        []Promo `json:"promos,omitempty"`
	SubtotalCents int64   `json:"subtotal_cents"`
	DiscountCents int64   `json:"discount_cents"`
	TaxCents      int64   `json:"tax_cents"`
	// The total bill: the subtotal after the discount, plus tax. A percent
	// tip is a share of this (T3).
	BillCents  int64 `json:"bill_cents"`
	TipCents   int64 `json:"tip_cents"`
	TotalCents int64 `json:"total_cents"`
	// Problems that stop the order from being sent. Empty means it's good.
	Problems []Problem `json:"problems,omitempty"`
}

// Line is one line of the order, priced.
type Line struct {
	// What it is in words, like "Medium pizza".
	Name       string    `json:"name"`
	Quantity   int64     `json:"quantity"`
	BaseCents  int64     `json:"base_cents"`
	Toppings   []Topping `json:"toppings"`
	UnitCents  int64     `json:"unit_cents"`
	TotalCents int64     `json:"total_cents"`
}

// Topping is one topping on a line, with what it costs on that line.
type Topping struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Cents int64  `json:"cents"`
}

// Promo is one code on the order, and whether it took anything off.
type Promo struct {
	Code          string `json:"code"`
	Describe      string `json:"describe"`
	Applied       bool   `json:"applied"`
	DiscountCents int64  `json:"discount_cents"`
	// Why it wasn't applied, like "needs an order over $20.00" (D4).
	Reason string `json:"reason,omitempty"`
}

// Problem is one thing wrong with an order. Line is the line it's about,
// counted from 1, or 0 when it's about the whole order.
type Problem struct {
	Code    string `json:"code"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// The kinds of problem an order can have.
const (
	EmptyOrder     = "empty_order"
	UnknownItem    = "unknown_item"
	SizeNeeded     = "size_needed"
	UnknownSize    = "unknown_size"
	SizeNotWanted  = "size_not_wanted"
	BadQuantity    = "bad_quantity"
	UnknownTopping = "unknown_topping"
	ToppingTwice   = "topping_twice"
	OrderTooLarge  = "order_too_large"
	UnknownPromo   = "unknown_promo"
	PromoTwice     = "promo_twice"
	PromoConflict  = "promo_conflict"
	BadTip         = "bad_tip"
)

// Calculate prices an order against a menu. It always returns every amount
// it could work out, and every problem it found (O5).
func Calculate(m menu.Menu, o order.Order) Price {
	var p Price
	problem := func(code string, line int, format string, args ...any) {
		p.Problems = append(p.Problems, Problem{Code: code, Line: line, Message: fmt.Sprintf(format, args...)})
	}

	if len(o.Lines) == 0 {
		problem(EmptyOrder, 0, "An order needs at least one item.")
	}

	tooLarge := false
	for i, l := range o.Lines {
		n := i + 1
		line := Line{Quantity: l.Quantity, Toppings: []Topping{}}
		base, ok := baseOf(m, l, n, &line, problem)
		if l.Quantity < 1 {
			problem(BadQuantity, n, "Line %d has a quantity of %d. It has to be at least 1.", n, l.Quantity)
			ok = false
		}
		// A topping is a share of the line's base price and nothing else (P3).
		unit := base
		seen := map[string]bool{}
		for _, id := range l.Toppings {
			t, tier, found := m.Topping(id)
			switch {
			case !found:
				problem(UnknownTopping, n, "Line %d has %q, which isn't a topping. The toppings are %s.", n, id, list(toppingIDs(m)))
				ok = false
			case seen[id]:
				problem(ToppingTwice, n, "Line %d has %s twice. A topping goes on once.", n, t.Name)
				ok = false
			default:
				seen[id] = true
				cents := money.Share(base, tier.RateBP, 10_000)
				line.Toppings = append(line.Toppings, Topping{ID: t.ID, Name: t.Name, Cents: cents})
				unit += cents
			}
		}
		if ok {
			line.BaseCents, line.UnitCents = base, unit
			// The limit is checked before the multiply, so a huge
			// quantity is refused and never worked out (O7).
			if unit > 0 && l.Quantity > m.MaxSubtotalCents/unit {
				tooLarge = true
			} else {
				line.TotalCents = unit * l.Quantity
				p.SubtotalCents += line.TotalCents
			}
		}
		p.Lines = append(p.Lines, line)
	}
	if tooLarge || p.SubtotalCents > m.MaxSubtotalCents {
		problem(OrderTooLarge, 0, "This order is over %s before the discount, tax and tip. That's the most one order can be.", money.Format(m.MaxSubtotalCents))
		p.SubtotalCents = 0
		for i := range p.Lines {
			p.Lines[i].TotalCents = 0
		}
	}

	// Each code is worked out on the subtotal. Together they never take
	// off more than the subtotal (P6).
	left := p.SubtotalCents
	var on []string
	for _, typed := range o.PromoCodes {
		code := menu.Code(typed)
		promo, found := m.Promo(code)
		if !found {
			problem(UnknownPromo, 0, "%q isn't a promo code.", typed)
			continue
		}
		if clash := clashWith(m, code, on); clash == code {
			problem(PromoTwice, 0, "%s is on the order twice.", code)
			continue
		} else if clash != "" {
			problem(PromoConflict, 0, "%s can't be used with %s.", code, clash)
			continue
		}
		on = append(on, code)
		res := Promo{Code: code, Describe: promo.Describe(), Applied: true}
		if c := promo.Condition; c != nil {
			if met, why := menu.Conditions[c.Kind](c.Amount, p.SubtotalCents); !met {
				res.Applied, res.Reason = false, why
			}
		}
		if res.Applied {
			res.DiscountCents = min(menu.Effects[promo.Effect.Kind](promo.Effect.Amount, p.SubtotalCents), left)
			left -= res.DiscountCents
			p.DiscountCents += res.DiscountCents
		}
		p.Promos = append(p.Promos, res)
	}

	// Tax is on the subtotal after the discount. The tip isn't taxed (P7).
	p.TaxCents = money.Share(p.SubtotalCents-p.DiscountCents, m.TaxRateBP, 10_000)
	p.BillCents = p.SubtotalCents - p.DiscountCents + p.TaxCents

	switch o.Tip.Mode {
	case order.TipNone:
		if o.Tip.Value != 0 {
			problem(BadTip, 0, "The tip has an amount but doesn't say if it's dollars or percent.")
		}
	case order.TipDollars:
		if o.Tip.Value < 0 || o.Tip.Value > p.BillCents {
			problem(BadTip, 0, "A tip of %s is outside the range for this order. It can be from $0.00 to %s.", money.Format(o.Tip.Value), money.Format(p.BillCents))
		} else {
			p.TipCents = o.Tip.Value
		}
	case order.TipPercent:
		if o.Tip.Value < 0 || o.Tip.Value > 100 {
			problem(BadTip, 0, "A tip of %d%% is outside the range. It can be from 0%% to 100%%.", o.Tip.Value)
		} else {
			p.TipCents = money.Share(p.BillCents, o.Tip.Value, 100)
		}
	default:
		problem(BadTip, 0, "A tip is %q or %q, not %q.", order.TipDollars, order.TipPercent, o.Tip.Mode)
	}

	p.TotalCents = p.BillCents + p.TipCents
	return p
}

// baseOf finds a line's base price from the menu (P2), and names the line.
// An item with sizes needs one. An item without sizes can't have one (M3).
func baseOf(m menu.Menu, l order.Line, n int, line *Line, problem func(string, int, string, ...any)) (int64, bool) {
	item, found := m.Item(l.Item)
	if !found {
		line.Name = l.Item
		problem(UnknownItem, n, "Line %d is %q, which isn't on the menu. The menu has %s.", n, l.Item, list(itemIDs(m)))
		return 0, false
	}
	line.Name = item.Name
	if len(item.Sizes) == 0 {
		if l.Size != "" {
			problem(SizeNotWanted, n, "Line %d asks for a %s %s. It doesn't come in sizes.", n, l.Size, item.Name)
			return 0, false
		}
		first, size := utf8.DecodeRuneInString(item.Name)
		line.Name = string(unicode.ToUpper(first)) + item.Name[size:]
		return item.BaseCents, true
	}
	if l.Size == "" {
		problem(SizeNeeded, n, "Line %d needs a size. The sizes are %s.", n, list(sizeIDs(item)))
		return 0, false
	}
	size, found := item.Size(l.Size)
	if !found {
		problem(UnknownSize, n, "Line %d asks for %q, which isn't a size. The sizes are %s.", n, l.Size, list(sizeIDs(item)))
		return 0, false
	}
	line.Name = size.Name + " " + item.Name
	return size.BaseCents, true
}

// clashWith returns the code already on the order that stops this one being
// added: the same code, or one it conflicts with (D3). Empty means none.
func clashWith(m menu.Menu, code string, on []string) string {
	for _, other := range on {
		if other == code || m.Conflict(code, other) {
			return other
		}
	}
	return ""
}

func itemIDs(m menu.Menu) []string {
	ids := make([]string, len(m.Items))
	for i, it := range m.Items {
		ids[i] = it.ID
	}
	return ids
}

func sizeIDs(it menu.Item) []string {
	ids := make([]string, len(it.Sizes))
	for i, s := range it.Sizes {
		ids[i] = s.ID
	}
	return ids
}

func toppingIDs(m menu.Menu) []string {
	ids := make([]string, len(m.Toppings))
	for i, t := range m.Toppings {
		ids[i] = t.ID
	}
	return ids
}

// list joins words the way a sentence does: "small, medium and large".
func list(words []string) string {
	switch len(words) {
	case 0:
		return "nothing"
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// Blocking returns the problems other than an empty order. The builder
// refuses a command that would cause one of these, and lets an order be
// empty while it's being built.
func (p Price) Blocking() []Problem {
	var out []Problem
	for _, pr := range p.Problems {
		if pr.Code != EmptyOrder {
			out = append(out, pr)
		}
	}
	return out
}
