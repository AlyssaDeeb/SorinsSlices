package menu

import (
	"fmt"

	"github.com/AlyssaDeeb/SorinsSlices/internal/money"
)

// Condition decides whether a promo applies to an order with this subtotal.
// When it doesn't, why is what to tell the customer.
type Condition func(amount, subtotalCents int64) (ok bool, why string)

// Effect works out a promo's discount for an order with this subtotal.
type Effect func(amount, subtotalCents int64) (discountCents int64)

// Conditions are the kinds of condition a promo can have, by name. A new
// kind, like "only on Tuesdays", is one more entry here. The pricing
// function doesn't change.
var Conditions = map[string]Condition{
	// The subtotal has to be more than the amount. Exactly the amount
	// doesn't qualify (D2).
	"subtotal_over": func(amount, subtotal int64) (bool, string) {
		return subtotal > amount, fmt.Sprintf("needs an order over %s", money.Format(amount))
	},
}

// Effects are the kinds of discount a promo can give, by name.
var Effects = map[string]Effect{
	// The amount is basis points of the subtotal, rounded half up (P8).
	"percent_off": func(amount, subtotal int64) int64 { return money.Share(subtotal, amount, 10_000) },
	// The amount is cents.
	"amount_off": func(amount, subtotal int64) int64 { return amount },
}

// Describe says what a promo's effect is, for a receipt: "10% off" or "$5.00 off".
func (p Promo) Describe() string {
	if p.Effect.Kind == "percent_off" {
		return Percent(p.Effect.Amount) + " off"
	}
	return money.Format(p.Effect.Amount) + " off"
}

// Percent prints basis points as a percentage: 650 is 6.5%, 1000 is 10%.
func Percent(bp int64) string {
	if bp%100 == 0 {
		return fmt.Sprintf("%d%%", bp/100)
	}
	if bp%10 == 0 {
		return fmt.Sprintf("%d.%d%%", bp/100, bp%100/10)
	}
	return fmt.Sprintf("%d.%02d%%", bp/100, bp%100)
}

func conditionKinds() map[string]bool {
	kinds := map[string]bool{}
	for k := range Conditions {
		kinds[k] = true
	}
	return kinds
}

func effectKinds() map[string]bool {
	kinds := map[string]bool{}
	for k := range Effects {
		kinds[k] = true
	}
	return kinds
}
