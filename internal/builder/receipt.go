package builder

import (
	"fmt"
	"strings"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/money"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/pricing"
)

// How wide a receipt is, in characters.
const width = 40

// row is a label on the left and an amount on the right.
func row(label string, cents int64) string {
	amount := money.Format(cents)
	return fmt.Sprintf("%-*s%s", width-len(amount), label, amount)
}

// Receipt is the written description of an order (O4). It gives each
// line's quantity, size and toppings, then every amount down to the total,
// laid out the way a receipt is.
func Receipt(m menu.Menu, o order.Order, p pricing.Price) string {
	if len(o.Lines) == 0 {
		return "Nothing in the order yet.\n"
	}
	var b strings.Builder
	for _, l := range p.Lines {
		fmt.Fprintln(&b, row(fmt.Sprintf("%d x %s", l.Quantity, l.Name), l.TotalCents))
		names := make([]string, len(l.Toppings))
		for i, t := range l.Toppings {
			names[i] = t.Name
		}
		if len(names) == 0 {
			names = []string{"no toppings"}
		}
		// A long list of toppings wraps, and stays indented.
		line := "   "
		for i, name := range names {
			if i < len(names)-1 {
				name += ","
			}
			if len(line)+1+len(name) > width {
				fmt.Fprintln(&b, line)
				line = "   "
			}
			line += " " + name
		}
		fmt.Fprintln(&b, line)
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, row("Subtotal", p.SubtotalCents))
	for _, pr := range p.Promos {
		if pr.Applied {
			fmt.Fprintln(&b, row(pr.Code+", "+pr.Describe, -pr.DiscountCents))
		} else {
			fmt.Fprintf(&b, "%s, not applied: %s\n", pr.Code, pr.Reason)
		}
	}
	fmt.Fprintln(&b, row("Tax, "+menu.Percent(m.TaxRateBP), p.TaxCents))
	switch o.Tip.Mode {
	case order.TipPercent:
		fmt.Fprintln(&b, row(fmt.Sprintf("Tip, %d%%", o.Tip.Value), p.TipCents))
	case order.TipDollars:
		fmt.Fprintln(&b, row("Tip", p.TipCents))
	}
	fmt.Fprintln(&b, row("Total", p.TotalCents))
	return b.String()
}
