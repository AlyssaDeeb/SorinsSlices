package pricing

import (
	"encoding/json"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
)

// realMenu is the restaurant's own menu.
func realMenu(t testing.TB) menu.Menu {
	t.Helper()
	m, err := menu.Default()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// menuWith is the real menu with rows added. It goes through the same
// checks as the real one, so a test can't price a menu the service
// would refuse.
func menuWith(t testing.TB, edit func(m map[string]any)) menu.Menu {
	t.Helper()
	wire, _ := json.Marshal(realMenu(t))
	var loose map[string]any
	if err := json.Unmarshal(wire, &loose); err != nil {
		t.Fatal(err)
	}
	edit(loose)
	wire, _ = json.Marshal(loose)
	m, err := menu.Parse(wire)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func add(m map[string]any, list string, row map[string]any) {
	rows, _ := m[list].([]any)
	m[list] = append(rows, row)
}

// withPenny adds a one-cent item with no sizes, so a test can land a
// subtotal on an exact cent.
func withPenny(t testing.TB) menu.Menu {
	return menuWith(t, func(m map[string]any) {
		add(m, "items", map[string]any{"id": "penny", "name": "penny", "base_cents": 1})
	})
}

func pizza(size string, qty int64, toppings ...string) order.Line {
	return order.Line{Item: "pizza", Size: size, Quantity: qty, Toppings: toppings}
}

func orderOf(lines ...order.Line) order.Order { return order.Order{Lines: lines} }

// good prices an order and fails the test if it has any problem.
func good(t *testing.T, m menu.Menu, o order.Order) Price {
	t.Helper()
	p := Calculate(m, o)
	if len(p.Problems) > 0 {
		t.Fatalf("the order has problems: %+v", p.Problems)
	}
	return p
}

// wantProblem prices an order and fails unless it has exactly this problem.
func wantProblem(t *testing.T, m menu.Menu, o order.Order, code, says string) Price {
	t.Helper()
	p := Calculate(m, o)
	if len(p.Problems) != 1 || p.Problems[0].Code != code {
		t.Fatalf("problems = %+v, want one %s", p.Problems, code)
	}
	if !strings.Contains(p.Problems[0].Message, says) {
		t.Fatalf("the message is %q, want it to say %q", p.Problems[0].Message, says)
	}
	return p
}

// The README's example order, amount by amount.
func TestWorkedExample_P5_P6_P7(t *testing.T) {
	o := orderOf(pizza("medium", 2, "pepperoni", "bacon"), pizza("large", 1))
	o.PromoCodes = []string{"ILOVEPIZZA"}
	o.Tip = order.Tip{Mode: order.TipPercent, Value: 15}
	p := good(t, realMenu(t), o)
	want := Price{SubtotalCents: 2866, DiscountCents: 287, TaxCents: 168, BillCents: 2747, TipCents: 412, TotalCents: 3159}
	if p.SubtotalCents != want.SubtotalCents || p.DiscountCents != want.DiscountCents || p.TaxCents != want.TaxCents ||
		p.BillCents != want.BillCents || p.TipCents != want.TipCents || p.TotalCents != want.TotalCents {
		t.Errorf("got %+v", p)
	}
	if p.Lines[0].Name != "Medium pizza" || p.Lines[0].UnitCents != 833 || p.Lines[0].TotalCents != 1666 {
		t.Errorf("line 1 = %+v", p.Lines[0])
	}
	if p.Lines[1].Name != "Large pizza" || p.Lines[1].TotalCents != 1200 {
		t.Errorf("line 2 = %+v", p.Lines[1])
	}
}

// A topping is a share of the plain pizza's price. The table is every size
// against both tiers, worked out by hand.
func TestToppingIsPricedOnTheBase_P2_P3(t *testing.T) {
	m := realMenu(t)
	cases := []struct {
		size                 string
		base, basic, premium int64
	}{
		{"small", 500, 40, 55},
		{"medium", 700, 56, 77},
		{"large", 1200, 96, 132},
	}
	for _, c := range cases {
		plain := good(t, m, orderOf(pizza(c.size, 1)))
		if plain.SubtotalCents != c.base {
			t.Errorf("a plain %s is %d, want %d", c.size, plain.SubtotalCents, c.base)
		}
		for _, id := range []string{"pepperoni", "sausage", "extra-cheese", "onions", "black-olives", "green-peppers"} {
			if got := good(t, m, orderOf(pizza(c.size, 1, id))).Lines[0].Toppings[0].Cents; got != c.basic {
				t.Errorf("%s on a %s is %d, want %d", id, c.size, got, c.basic)
			}
		}
		for _, id := range []string{"bacon", "chicken", "garlic", "artichoke-hearts", "sun-dried-tomatoes", "pineapple"} {
			if got := good(t, m, orderOf(pizza(c.size, 1, id))).Lines[0].Toppings[0].Cents; got != c.premium {
				t.Errorf("%s on a %s is %d, want %d", id, c.size, got, c.premium)
			}
		}
	}
}

// Nothing but the base price changes what a topping costs.
func TestNothingElseChangesAToppingsPrice_P3(t *testing.T) {
	m := realMenu(t)
	bacon := func(p Price) int64 {
		for _, tp := range p.Lines[0].Toppings {
			if tp.ID == "bacon" {
				return tp.Cents
			}
		}
		t.Fatal("no bacon")
		return 0
	}
	alone := good(t, m, orderOf(pizza("medium", 1, "bacon")))
	if bacon(alone) != 77 {
		t.Fatalf("bacon on a medium is %d, want 77", bacon(alone))
	}

	// Other toppings don't stack. Bacon is 11% of $7.00, not of $7.56.
	withPepperoni := good(t, m, orderOf(pizza("medium", 1, "pepperoni", "bacon")))
	if bacon(withPepperoni) != 77 || withPepperoni.SubtotalCents != 833 {
		t.Errorf("with pepperoni: bacon %d, line %d, want 77 and 833", bacon(withPepperoni), withPepperoni.SubtotalCents)
	}
	// Every topping at once is still each one's own share.
	all := good(t, m, orderOf(pizza("medium", 1, "pepperoni", "sausage", "extra-cheese", "onions", "black-olives", "green-peppers",
		"bacon", "chicken", "garlic", "artichoke-hearts", "sun-dried-tomatoes", "pineapple")))
	if want := int64(700 + 6*56 + 6*77); all.SubtotalCents != want {
		t.Errorf("a medium with everything is %d, want %d", all.SubtotalCents, want)
	}
	// The order they're added in doesn't matter.
	reversed := good(t, m, orderOf(pizza("medium", 1, "bacon", "pepperoni")))
	if reversed.SubtotalCents != withPepperoni.SubtotalCents {
		t.Errorf("bacon first gives %d, pepperoni first gives %d", reversed.SubtotalCents, withPepperoni.SubtotalCents)
	}
	// Quantity multiplies the line. It doesn't change the topping.
	three := good(t, m, orderOf(pizza("medium", 3, "pepperoni", "bacon")))
	if bacon(three) != 77 || three.SubtotalCents != 2499 {
		t.Errorf("three of them: bacon %d, line %d, want 77 and 2499", bacon(three), three.SubtotalCents)
	}
	// A discount, the tax and a tip don't change it either.
	o := orderOf(pizza("medium", 1, "bacon"))
	o.PromoCodes = []string{"ILOVEPIZZA"}
	o.Tip = order.Tip{Mode: order.TipPercent, Value: 20}
	if got := bacon(good(t, m, o)); got != 77 {
		t.Errorf("with a promo and a tip, bacon is %d, want 77", got)
	}
	// Another line doesn't change it.
	if got := bacon(good(t, m, orderOf(pizza("medium", 1, "bacon"), pizza("large", 4, "garlic")))); got != 77 {
		t.Errorf("beside a large, bacon is %d, want 77", got)
	}
}

// Changing a line's size reprices every topping on it from the new base.
func TestSizeChangeRepricesToppings_P4(t *testing.T) {
	m := realMenu(t)
	want := map[string]int64{"small": 595, "medium": 833, "large": 1428}
	line := pizza("medium", 1, "pepperoni", "bacon")
	for _, size := range []string{"medium", "large", "medium", "small", "large", "small"} {
		line.Size = size
		got := good(t, m, orderOf(line))
		fresh := good(t, m, orderOf(pizza(size, 1, "pepperoni", "bacon")))
		if got.SubtotalCents != want[size] || got.SubtotalCents != fresh.SubtotalCents {
			t.Errorf("resized to %s: %d, built fresh: %d, want %d", size, got.SubtotalCents, fresh.SubtotalCents, want[size])
		}
	}
}

func TestLinesAddUp_P5(t *testing.T) {
	p := good(t, realMenu(t), orderOf(pizza("small", 2), pizza("medium", 1, "onions"), pizza("large", 3, "garlic", "chicken")))
	want := []int64{1000, 756, 3 * (1200 + 132 + 132)}
	var sum int64
	for i, l := range p.Lines {
		if l.TotalCents != want[i] || l.TotalCents != l.UnitCents*l.Quantity {
			t.Errorf("line %d is %d, want %d", i+1, l.TotalCents, want[i])
		}
		sum += l.TotalCents
	}
	if p.SubtotalCents != sum {
		t.Errorf("the subtotal is %d and the lines add up to %d", p.SubtotalCents, sum)
	}
}

// Tax is 6.5% of the subtotal after the discount, and the tip isn't taxed.
// Several of these land exactly on half a cent.
func TestTax_P7_P8(t *testing.T) {
	m := realMenu(t)
	cases := []struct {
		name  string
		o     order.Order
		after int64
		tax   int64
	}{
		{"a small: 32.5 cents rounds up", orderOf(pizza("small", 1)), 500, 33},
		{"a medium: 45.5 cents rounds up", orderOf(pizza("medium", 1)), 700, 46},
		{"a large: exactly 78 cents", orderOf(pizza("large", 1)), 1200, 78},
		{"two smalls: exactly 65 cents", orderOf(pizza("small", 2)), 1000, 65},
		{"a small with pepperoni: 35.1 cents rounds down", orderOf(pizza("small", 1, "pepperoni")), 540, 35},
		{"a medium with bacon: 50.505 cents rounds up", orderOf(pizza("medium", 1, "bacon")), 777, 51},
	}
	for _, c := range cases {
		p := good(t, m, c.o)
		if p.SubtotalCents != c.after || p.TaxCents != c.tax {
			t.Errorf("%s: subtotal %d, tax %d, want %d and %d", c.name, p.SubtotalCents, p.TaxCents, c.after, c.tax)
		}
	}

	// The discount comes off before the tax is worked out.
	o := orderOf(pizza("large", 2))
	o.PromoCodes = []string{"ILOVEPIZZA"}
	p := good(t, m, o)
	if p.DiscountCents != 240 || p.TaxCents != 140 {
		t.Errorf("discount %d, tax %d, want 240 and 140 (6.5%% of $21.60)", p.DiscountCents, p.TaxCents)
	}

	// A tip doesn't change the tax.
	for _, tip := range []order.Tip{{Mode: order.TipDollars, Value: 500}, {Mode: order.TipPercent, Value: 100}} {
		o.Tip = tip
		if got := good(t, m, o).TaxCents; got != 140 {
			t.Errorf("with a tip of %+v the tax is %d, want 140", tip, got)
		}
	}
}

// Both codes, SAVE5 at its edge, and the two together.
func TestPromoCodes_D1_D2_D3(t *testing.T) {
	m := withPenny(t)
	with := func(o order.Order, codes ...string) order.Order { o.PromoCodes = codes; return o }
	penny := order.Line{Item: "penny", Quantity: 1}

	p := good(t, m, with(orderOf(pizza("large", 1)), "ILOVEPIZZA"))
	if p.DiscountCents != 120 || !p.Promos[0].Applied || p.Promos[0].Describe != "10% off" {
		t.Errorf("ILOVEPIZZA on $12.00: %+v", p)
	}
	// 10% of $8.33 is 83.3 cents, which rounds down.
	if p := good(t, m, with(orderOf(pizza("medium", 1, "pepperoni", "bacon")), "ILOVEPIZZA")); p.DiscountCents != 83 {
		t.Errorf("ILOVEPIZZA on $8.33 took off %d, want 83", p.DiscountCents)
	}
	// 10% of $5.55 is 55.5 cents, which rounds up.
	if p := good(t, m, with(orderOf(pizza("small", 1, "bacon")), "ILOVEPIZZA")); p.DiscountCents != 56 {
		t.Errorf("ILOVEPIZZA on $5.55 took off %d, want 56", p.DiscountCents)
	}

	// Exactly $20.00 isn't over $20.00. The code stays on and takes nothing off.
	p = good(t, m, with(orderOf(pizza("small", 4)), "SAVE5"))
	if p.SubtotalCents != 2000 || p.DiscountCents != 0 || p.Promos[0].Applied || p.Promos[0].Reason != "needs an order over $20.00" {
		t.Errorf("SAVE5 at $20.00: %+v", p)
	}
	// One cent more and it applies.
	p = good(t, m, with(orderOf(pizza("small", 4), penny), "SAVE5"))
	if p.SubtotalCents != 2001 || p.DiscountCents != 500 || !p.Promos[0].Applied || p.TaxCents != 98 {
		t.Errorf("SAVE5 at $20.01: %+v", p)
	}
	// The $20 is counted before the tip, so a tip can't push an order over.
	o := with(orderOf(pizza("small", 4)), "SAVE5")
	o.Tip = order.Tip{Mode: order.TipDollars, Value: 1000}
	if p := good(t, m, o); p.DiscountCents != 0 {
		t.Errorf("a tip made SAVE5 apply: %+v", p)
	}

	// The two together are refused, whichever is first, and the first stays.
	for _, codes := range [][]string{{"SAVE5", "ILOVEPIZZA"}, {"ILOVEPIZZA", "SAVE5"}} {
		p := wantProblem(t, m, with(orderOf(pizza("large", 2)), codes...), PromoConflict, codes[1]+" can't be used with "+codes[0])
		if len(p.Promos) != 1 || p.Promos[0].Code != codes[0] {
			t.Errorf("%v: the promos on the order are %+v", codes, p.Promos)
		}
	}
	wantProblem(t, m, with(orderOf(pizza("large", 2)), "SAVE5", "save5"), PromoTwice, "twice")
	wantProblem(t, m, with(orderOf(pizza("large", 2)), "FREEPIZZA"), UnknownPromo, `"FREEPIZZA" isn't a promo code`)

	// However it's typed, it's the same code.
	if p := good(t, m, with(orderOf(pizza("large", 1)), "  iLovePizza ")); p.DiscountCents != 120 || p.Promos[0].Code != "ILOVEPIZZA" {
		t.Errorf("typed loosely: %+v", p)
	}
}

// A tip in dollars and in percent, at the edges of its range.
func TestTip_T1_T3_T4(t *testing.T) {
	m := realMenu(t)
	base := orderOf(pizza("small", 1)) // $5.00, tax $0.33, bill $5.33
	tip := func(mode string, v int64) order.Order {
		o := base.Clone()
		o.Tip = order.Tip{Mode: mode, Value: v}
		return o
	}
	cases := []struct {
		name string
		o    order.Order
		want int64
	}{
		{"no tip", base, 0},
		{"$0.00", tip(order.TipDollars, 0), 0},
		{"$2.00", tip(order.TipDollars, 200), 200},
		{"the whole bill in dollars", tip(order.TipDollars, 533), 533},
		{"0%", tip(order.TipPercent, 0), 0},
		{"15% is 79.95 cents, up", tip(order.TipPercent, 15), 80},
		{"20% is 106.6 cents, up", tip(order.TipPercent, 20), 107},
		{"10% is 53.3 cents, down", tip(order.TipPercent, 10), 53},
		{"50% is 266.5 cents, up", tip(order.TipPercent, 50), 267},
		{"100%", tip(order.TipPercent, 100), 533},
	}
	for _, c := range cases {
		p := good(t, m, c.o)
		if p.BillCents != 533 || p.TipCents != c.want || p.TotalCents != 533+c.want {
			t.Errorf("%s: bill %d, tip %d, total %d, want tip %d", c.name, p.BillCents, p.TipCents, p.TotalCents, c.want)
		}
	}

	// A percent tip is a share of the bill after the discount, with tax.
	o := orderOf(pizza("large", 2))
	o.PromoCodes = []string{"ILOVEPIZZA"}
	o.Tip = order.Tip{Mode: order.TipPercent, Value: 10}
	if p := good(t, m, o); p.BillCents != 2300 || p.TipCents != 230 {
		t.Errorf("10%% of a $23.00 bill: bill %d, tip %d", p.BillCents, p.TipCents)
	}

	// Outside the range is a problem, and no tip is charged.
	bad := []struct {
		o    order.Order
		says string
	}{
		{tip(order.TipDollars, 534), "from $0.00 to $5.33"},
		{tip(order.TipDollars, -1), "from $0.00 to $5.33"},
		{tip(order.TipPercent, 101), "from 0% to 100%"},
		{tip(order.TipPercent, -5), "from 0% to 100%"},
		{tip("pizzas", 2), `not "pizzas"`},
		{tip(order.TipNone, 300), "doesn't say if it's dollars or percent"},
	}
	for _, c := range bad {
		if p := wantProblem(t, m, c.o, BadTip, c.says); p.TipCents != 0 || p.TotalCents != 533 {
			t.Errorf("%+v: tip %d, total %d", c.o.Tip, p.TipCents, p.TotalCents)
		}
	}
}

// An order of exactly $1,000.00 is fine, and one cent more isn't.
func TestOrderLimit_O7(t *testing.T) {
	m := withPenny(t)
	penny := order.Line{Item: "penny", Quantity: 1}

	p := good(t, m, orderOf(pizza("small", 200)))
	if p.SubtotalCents != 100000 {
		t.Fatalf("200 smalls are %d", p.SubtotalCents)
	}
	wantProblem(t, m, orderOf(pizza("small", 200), penny), OrderTooLarge, "over $1,000.00")
	wantProblem(t, m, orderOf(pizza("small", 201)), OrderTooLarge, "over $1,000.00")

	// The limit is on the subtotal, before a discount brings it down.
	o := orderOf(pizza("small", 200), penny)
	o.PromoCodes = []string{"ILOVEPIZZA"}
	wantProblem(t, m, o, OrderTooLarge, "over $1,000.00")

	// A quantity too big to multiply is refused, not worked out.
	for _, qty := range []int64{math.MaxInt64, math.MaxInt64 / 2, 1 << 40} {
		p := wantProblem(t, m, orderOf(pizza("large", qty, "bacon")), OrderTooLarge, "over $1,000.00")
		if p.SubtotalCents != 0 || p.TotalCents != 0 || p.Lines[0].TotalCents != 0 {
			t.Errorf("a quantity of %d was priced: %+v", qty, p)
		}
	}

	// The limit comes from the menu, so it changes without touching the code.
	small := menuWith(t, func(m map[string]any) { m["max_subtotal_cents"] = 1000 })
	good(t, small, orderOf(pizza("small", 2)))
	wantProblem(t, small, orderOf(pizza("small", 3)), OrderTooLarge, "over $10.00")
}

// Each way an order can be wrong has its own problem, with a message that
// says what would be right.
func TestEachProblem_O1_O2_O3(t *testing.T) {
	m := withPenny(t)
	cases := []struct {
		name string
		o    order.Order
		code string
		says string
	}{
		{"no lines", orderOf(), EmptyOrder, "at least one item"},
		{"an item that isn't there", orderOf(order.Line{Item: "calzone", Quantity: 1}), UnknownItem, "The menu has pizza and penny"},
		{"a pizza with no size", orderOf(order.Line{Item: "pizza", Quantity: 1}), SizeNeeded, "The sizes are small, medium and large"},
		{"a size that isn't there", orderOf(pizza("huge", 1)), UnknownSize, `"huge", which isn't a size. The sizes are small, medium and large`},
		{"a size on something with none", orderOf(order.Line{Item: "penny", Size: "large", Quantity: 1}), SizeNotWanted, "doesn't come in sizes"},
		{"a quantity of zero", orderOf(pizza("small", 0)), BadQuantity, "at least 1"},
		{"a negative quantity", orderOf(pizza("small", -2)), BadQuantity, "at least 1"},
		{"a topping that isn't there", orderOf(pizza("small", 1, "anchovies")), UnknownTopping, `"anchovies", which isn't a topping. The toppings are pepperoni, sausage`},
		{"a topping twice", orderOf(pizza("small", 1, "bacon", "bacon")), ToppingTwice, "bacon twice"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := wantProblem(t, m, c.o, c.code, c.says)
			if p.TotalCents != 0 {
				t.Errorf("a bad line was charged: %+v", p)
			}
		})
	}
}

// Every problem comes back at once, each naming its line.
func TestEveryProblemAtOnce_O5(t *testing.T) {
	o := orderOf(pizza("huge", 1), pizza("small", 0, "anchovies", "bacon", "bacon"), pizza("medium", 1))
	o.PromoCodes = []string{"NOPE"}
	o.Tip = order.Tip{Mode: order.TipPercent, Value: 500}
	p := Calculate(realMenu(t), o)
	want := []struct {
		code string
		line int
	}{{UnknownSize, 1}, {BadQuantity, 2}, {UnknownTopping, 2}, {ToppingTwice, 2}, {UnknownPromo, 0}, {BadTip, 0}}
	if len(p.Problems) != len(want) {
		t.Fatalf("%d problems, want %d: %+v", len(p.Problems), len(want), p.Problems)
	}
	for i, w := range want {
		if p.Problems[i].Code != w.code || p.Problems[i].Line != w.line {
			t.Errorf("problem %d is %s on line %d, want %s on line %d", i+1, p.Problems[i].Code, p.Problems[i].Line, w.code, w.line)
		}
	}
	// The good line is still priced, so the customer sees what they have.
	if p.SubtotalCents != 700 || len(p.Lines) != 3 {
		t.Errorf("subtotal %d over %d lines", p.SubtotalCents, len(p.Lines))
	}
	if got := len(p.Blocking()); got != len(want) {
		t.Errorf("%d blocking problems, want %d", got, len(want))
	}
	if got := Calculate(realMenu(t), orderOf()).Blocking(); len(got) != 0 {
		t.Errorf("an empty order is blocking: %+v", got)
	}
}

// New things on the menu are priced from the data alone. Nothing in this
// package knows about any of them.
func TestNewMenuRowsPriceFromData_M1_M3_D6(t *testing.T) {
	m := menuWith(t, func(m map[string]any) {
		// A new size, at a price that doesn't land on whole cents.
		pizza := m["items"].([]any)[0].(map[string]any)
		pizza["sizes"] = append(pizza["sizes"].([]any), map[string]any{"id": "party", "name": "Party", "base_cents": 1555})
		// A new topping in an old category, and two new categories.
		add(m, "toppings", map[string]any{"id": "mushrooms", "name": "mushrooms", "tier": "basic"})
		add(m, "topping_tiers", map[string]any{"id": "free", "name": "Free", "rate_bp": 0})
		add(m, "toppings", map[string]any{"id": "basil", "name": "basil", "tier": "free"})
		add(m, "topping_tiers", map[string]any{"id": "deluxe", "name": "Deluxe", "rate_bp": 2500})
		add(m, "toppings", map[string]any{"id": "truffle", "name": "truffle", "tier": "deluxe"})
		// An item with one price and no sizes.
		add(m, "items", map[string]any{"id": "calzone", "name": "calzone", "base_cents": 900})
		add(m, "items", map[string]any{"id": "eclair", "name": "éclair", "base_cents": 400})
		// A promo with its own condition, that conflicts with one code and not the other.
		add(m, "promos", map[string]any{
			"code":           "BIGNIGHT",
			"condition":      map[string]any{"kind": "subtotal_over", "amount": 5000},
			"effect":         map[string]any{"kind": "amount_off", "amount": 1000},
			"conflicts_with": []any{"ILOVEPIZZA"},
		})
	})

	// 8% of $15.55 is 124.4 cents and 11% is 171.05 cents. Both round down.
	p := good(t, m, orderOf(pizza("party", 1, "pepperoni", "bacon")))
	if p.Lines[0].Name != "Party pizza" || p.Lines[0].Toppings[0].Cents != 124 || p.Lines[0].Toppings[1].Cents != 171 || p.SubtotalCents != 1850 {
		t.Errorf("the party size: %+v", p.Lines[0])
	}
	p = good(t, m, orderOf(pizza("medium", 1, "mushrooms", "basil", "truffle")))
	if got := p.Lines[0].Toppings; got[0].Cents != 56 || got[1].Cents != 0 || got[2].Cents != 175 || p.SubtotalCents != 931 {
		t.Errorf("new toppings: %+v", got)
	}
	// An item with no sizes prices the same way: toppings are a share of its base.
	p = good(t, m, orderOf(order.Line{Item: "calzone", Quantity: 2, Toppings: []string{"pepperoni", "bacon"}}))
	if p.Lines[0].Name != "Calzone" || p.Lines[0].UnitCents != 900+72+99 || p.SubtotalCents != 2142 {
		t.Errorf("a calzone: %+v", p.Lines[0])
	}

	// A name that starts with a letter outside plain English still reads right.
	if p := good(t, m, orderOf(order.Line{Item: "eclair", Quantity: 1})); p.Lines[0].Name != "Éclair" {
		t.Errorf("an éclair is named %q", p.Lines[0].Name)
	}

	big := orderOf(pizza("large", 5)) // $60.00
	big.PromoCodes = []string{"BIGNIGHT"}
	if p := good(t, m, big); p.DiscountCents != 1000 {
		t.Errorf("BIGNIGHT on $60.00 took off %d", p.DiscountCents)
	}
	// At exactly its own threshold it doesn't apply.
	edge := orderOf(pizza("small", 10)) // $50.00
	edge.PromoCodes = []string{"BIGNIGHT"}
	if p := good(t, m, edge); p.DiscountCents != 0 || p.Promos[0].Reason != "needs an order over $50.00" {
		t.Errorf("BIGNIGHT at $50.00: %+v", p.Promos)
	}
	// It conflicts with ILOVEPIZZA, as its row says.
	big.PromoCodes = []string{"ILOVEPIZZA", "BIGNIGHT"}
	wantProblem(t, m, big, PromoConflict, "BIGNIGHT can't be used with ILOVEPIZZA")
	// It doesn't conflict with SAVE5, so the two stack, each on the subtotal.
	big.PromoCodes = []string{"SAVE5", "BIGNIGHT"}
	if p := good(t, m, big); p.DiscountCents != 1500 || len(p.Promos) != 2 {
		t.Errorf("SAVE5 with BIGNIGHT took off %d", p.DiscountCents)
	}
}

// A discount is never more than the subtotal, even when the codes on the
// order add up to more.
func TestDiscountNeverMoreThanTheSubtotal_P6(t *testing.T) {
	m := menuWith(t, func(m map[string]any) {
		add(m, "promos", map[string]any{"code": "TENOFF", "effect": map[string]any{"kind": "amount_off", "amount": 1000}})
		add(m, "promos", map[string]any{"code": "FREE", "effect": map[string]any{"kind": "percent_off", "amount": 10000}})
	})
	o := orderOf(pizza("small", 1))
	o.PromoCodes = []string{"TENOFF"}
	o.Tip = order.Tip{Mode: order.TipPercent, Value: 20}
	p := good(t, m, o)
	if p.DiscountCents != 500 || p.TaxCents != 0 || p.TipCents != 0 || p.TotalCents != 0 {
		t.Errorf("$10.00 off a $5.00 order: %+v", p)
	}
	o.PromoCodes = []string{"FREE", "TENOFF"}
	p = good(t, m, o)
	if p.DiscountCents != 500 || p.Promos[1].DiscountCents != 0 || p.TotalCents != 0 {
		t.Errorf("two codes worth more than the order: %+v", p)
	}
}

// Thousands of made-up orders, good and bad. Whatever goes in, the total
// is the sum of its parts and no amount is negative.
func TestTheTotalAlwaysAddsUp_P6(t *testing.T) {
	m := menuWith(t, func(m map[string]any) {
		add(m, "items", map[string]any{"id": "calzone", "name": "calzone", "base_cents": 999})
		add(m, "promos", map[string]any{"code": "TENOFF", "effect": map[string]any{"kind": "amount_off", "amount": 1000}})
	})
	r := rand.New(rand.NewSource(1))
	sizes := []string{"small", "medium", "large", "", "huge"}
	toppings := []string{"pepperoni", "sausage", "bacon", "garlic", "pineapple", "onions", "anchovies"}
	codes := []string{"ILOVEPIZZA", "SAVE5", "TENOFF", "save5", "NOPE"}
	modes := []string{order.TipNone, order.TipDollars, order.TipPercent, "other"}

	for i := 0; i < 20000; i++ {
		var o order.Order
		for n := r.Intn(5); n > 0; n-- {
			l := order.Line{Item: "pizza", Size: sizes[r.Intn(len(sizes))], Quantity: int64(r.Intn(60)) - 2}
			if r.Intn(6) == 0 {
				l = order.Line{Item: "calzone", Quantity: int64(r.Intn(300))}
			}
			for k := r.Intn(4); k > 0; k-- {
				l.Toppings = append(l.Toppings, toppings[r.Intn(len(toppings))])
			}
			o.Lines = append(o.Lines, l)
		}
		for n := r.Intn(3); n > 0; n-- {
			o.PromoCodes = append(o.PromoCodes, codes[r.Intn(len(codes))])
		}
		o.Tip = order.Tip{Mode: modes[r.Intn(len(modes))], Value: int64(r.Intn(4000)) - 100}

		p := Calculate(m, o)
		if p.TotalCents != p.SubtotalCents-p.DiscountCents+p.TaxCents+p.TipCents {
			t.Fatalf("order %d: the total doesn't add up: %+v from %+v", i, p, o)
		}
		if p.BillCents != p.SubtotalCents-p.DiscountCents+p.TaxCents {
			t.Fatalf("order %d: the bill doesn't add up: %+v", i, p)
		}
		for name, v := range map[string]int64{"subtotal": p.SubtotalCents, "discount": p.DiscountCents, "tax": p.TaxCents, "tip": p.TipCents, "total": p.TotalCents} {
			if v < 0 {
				t.Fatalf("order %d: the %s is %d: %+v", i, name, v, o)
			}
		}
		if p.DiscountCents > p.SubtotalCents || p.TipCents > p.BillCents || p.SubtotalCents > m.MaxSubtotalCents {
			t.Fatalf("order %d: an amount is over its limit: %+v from %+v", i, p, o)
		}
		var lines, promos int64
		for _, l := range p.Lines {
			if l.TotalCents < 0 || l.UnitCents < 0 {
				t.Fatalf("order %d: a line is negative: %+v", i, l)
			}
			lines += l.TotalCents
		}
		for _, pr := range p.Promos {
			promos += pr.DiscountCents
		}
		if lines != p.SubtotalCents || promos != p.DiscountCents {
			t.Fatalf("order %d: lines add to %d and promos to %d: %+v", i, lines, promos, p)
		}
		// Pricing the same order twice gives the same answer.
		if again := Calculate(m, o); again.TotalCents != p.TotalCents || len(again.Problems) != len(p.Problems) {
			t.Fatalf("order %d: priced twice, got %d then %d", i, p.TotalCents, again.TotalCents)
		}
	}
}
