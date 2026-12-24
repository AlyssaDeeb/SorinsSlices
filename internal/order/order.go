// Package order is the order itself: what the customer asked for, the
// statuses it moves through and which moves are allowed.
//
// It knows nothing about prices or storage. Pricing an order is the pricing
// package's job, and keeping one is the store's.
package order

// Order is what a customer asks for. It's what the builder sends and what
// the service prices.
type Order struct {
	Lines      []Line   `json:"lines"`
	PromoCodes []string `json:"promo_codes,omitempty"`
	Tip        Tip      `json:"tip"`
}

// Line is one row of an order. Size is empty when the item has no sizes.
type Line struct {
	Item     string   `json:"item"`
	Size     string   `json:"size,omitempty"`
	Quantity int64    `json:"quantity"`
	Toppings []string `json:"toppings"`
}

// The ways a tip can be given.
const (
	TipNone    = ""
	TipDollars = "dollars"
	TipPercent = "percent"
)

// Tip is a dollar amount or a percentage. Value is cents for a dollar tip
// and a whole number from 0 to 100 for a percent tip.
type Tip struct {
	Mode  string `json:"mode,omitempty"`
	Value int64  `json:"value,omitempty"`
}

// Clone copies an order all the way down, so changing the copy never
// changes the original.
func (o Order) Clone() Order {
	c := Order{Tip: o.Tip, PromoCodes: append([]string(nil), o.PromoCodes...)}
	for _, l := range o.Lines {
		l.Toppings = append([]string(nil), l.Toppings...)
		c.Lines = append(c.Lines, l)
	}
	return c
}
