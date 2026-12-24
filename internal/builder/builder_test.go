package builder

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/api"
	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/pricing"
	"github.com/AlyssaDeeb/SorinsSlices/internal/store"
)

var ctx = context.Background()

// service is the real order service over HTTP on a real SQLite file. Its
// menu can be swapped while it runs, the way a restart with a new menu would.
type service struct {
	t       *testing.T
	url     string
	store   *store.Store
	handler atomic.Pointer[http.Handler]
}

func startService(t *testing.T) *service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "slices.db"), ticking())
	if err != nil {
		t.Fatal(err)
	}
	s := &service{t: t, store: st}
	m, err := menu.Default()
	if err != nil {
		t.Fatal(err)
	}
	s.useMenu(m)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*s.handler.Load()).ServeHTTP(w, r) }))
	s.url = srv.URL
	t.Cleanup(func() { srv.Close(); st.Close() })
	return s
}

func (s *service) useMenu(m menu.Menu) {
	h := api.New(m, s.store, slog.New(slog.NewJSONHandler(io.Discard, nil)), ticking()).Handler()
	s.handler.Store(&h)
}

// ticking is a clock that's a second later every time it's read.
func ticking() func() time.Time {
	var mu sync.Mutex
	now := time.Date(2026, 1, 2, 18, 0, 0, 0, time.UTC)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(time.Second)
		return now
	}
}

// open starts a builder with its draft in a folder the test cleans up.
func (s *service) open() (*Builder, string) {
	s.t.Helper()
	path := filepath.Join(s.t.TempDir(), "draft.json")
	b, _, err := Open(ctx, NewClient(s.url, 2*time.Second), path)
	if err != nil {
		s.t.Fatal(err)
	}
	return b, path
}

// run types commands one after another and returns what the last one showed.
func run(b *Builder, commands ...string) string {
	var out string
	for _, c := range commands {
		out = b.Run(ctx, c)
	}
	return out
}

func wantTotal(t *testing.T, b *Builder, typed string, cents int64) string {
	t.Helper()
	out := b.Run(ctx, typed)
	if got := b.Price().TotalCents; got != cents {
		t.Fatalf("after %q the total is %d, want %d\n%s", typed, got, cents, out)
	}
	if !strings.Contains(out, "Total "+dollars(cents)) {
		t.Fatalf("after %q the customer wasn't shown %s:\n%s", typed, dollars(cents), out)
	}
	return out
}

func dollars(cents int64) string { return strings.TrimSpace(row("", cents)) }

// wantSays checks that a command's answer says something, and that the
// order is exactly as it was.
func wantRefused(t *testing.T, b *Builder, typed, says string) {
	t.Helper()
	before := b.Draft()
	out := b.Run(ctx, typed)
	if !strings.Contains(out, says) {
		t.Errorf("%q was answered with %q, want it to say %q", typed, out, says)
	}
	if !reflect.DeepEqual(b.Draft(), before) {
		t.Errorf("%q was refused but changed the order from %+v to %+v", typed, before.Order, b.Draft().Order)
	}
}

// The total is shown after every change, and it's right after each one:
// adding, quantity, promo, tip, size, toppings and removing.
func TestRunningTotal_P5(t *testing.T) {
	b, _ := startService(t).open()
	steps := []struct {
		typed string
		total int64
	}{
		{"add medium pepperoni bacon", 887},
		{"qty 1 2", 1774},
		{"add large", 3052},
		{"promo ilovepizza", 2747},
		{"tip 15%", 3159},
		{"size 2 small", 2387},
		{"topping add 2 extra cheese, garlic", 2492},
		{"topping remove 1 bacon", 2322},
		{"remove 2", 1666},
		{"tip 2", 1649},
		{"promo remove", 1810},
		{"tip none", 1610},
		{"add pizza large sun-dried tomatoes black olives", 3131},
		{"size 2 medium", 2497},
	}
	for _, s := range steps {
		wantTotal(t, b, s.typed, s.total)
	}
	// However it got here, the total is the same as pricing the order from scratch.
	m, _ := menu.Default()
	fresh := pricing.Calculate(m, order.Order{Lines: []order.Line{
		{Item: "pizza", Size: "medium", Quantity: 2, Toppings: []string{"pepperoni"}},
		{Item: "pizza", Size: "medium", Quantity: 1, Toppings: []string{"sun-dried-tomatoes", "black-olives"}},
	}})
	if got := b.Price(); !reflect.DeepEqual(got, fresh) {
		t.Errorf("the running price is\n%+v\nand a fresh count is\n%+v", got, fresh)
	}
}

// A tip in dollars and in percent, switching between them, the range, and
// what happens when the order drops under a dollar tip.
func TestTip_T1_T2_T3_T4_T5_T6(t *testing.T) {
	b, _ := startService(t).open()
	run(b, "add large", "qty 1 2", "add medium") // $31.00, tax $2.02, bill $33.02
	wantTotal(t, b, "tip 20", 5302)

	// The order drops to a $7.46 bill. $20.00 was 60.57% of $33.02, so the
	// tip becomes 60.57% of $7.46, which is 451.85 cents and rounds to $4.52.
	out := wantTotal(t, b, "remove 1", 1198)
	if !strings.Contains(out, "$20.00") || !strings.Contains(out, "lowered to $4.52") {
		t.Errorf("the customer wasn't told about the tip:\n%s", out)
	}
	if tip := b.Draft().Order.Tip; tip.Mode != order.TipDollars || tip.Value != 452 {
		t.Errorf("the tip is now %+v", tip)
	}

	// The customer can set it again, up to the whole bill and no further.
	wantTotal(t, b, "tip 7.46", 1492)
	wantRefused(t, b, "tip 7.47", "It can be from $0.00 to $7.46.")
	wantTotal(t, b, "tip $3", 1046)

	// A dollar tip that still fits stays where it is when the order changes.
	wantTotal(t, b, "add small", 1578) // $12.00 + $0.78 + $3.00
	wantTotal(t, b, "remove 2", 1046)

	// Switching to a percent, which then follows the order.
	wantTotal(t, b, "tip 10%", 821) // 10% of $7.46 is 74.6 cents, up to 75
	wantTotal(t, b, "add small", 1406)
	if got := b.Price().TipCents; got != 128 {
		t.Errorf("10%% of $12.78 is %d, want 128", got)
	}
	wantTotal(t, b, "tip 100%", 2556)
	wantTotal(t, b, "tip 0%", 1278)
	// And back to dollars.
	wantTotal(t, b, "tip 1.5", 1428)
	wantTotal(t, b, "tip none", 1278)

	for typed, says := range map[string]string{
		"tip 101%":   "from 0% to 100%",
		"tip -5%":    "from 0% to 100%",
		"tip 15.5%":  "A percent tip is a whole number",
		"tip lots%":  "isn't a percentage",
		"tip 3.505":  "isn't an amount",
		"tip -1":     "isn't an amount",
		"tip three":  "isn't an amount",
		"tip x":      "isn't an amount",
		"tip 1e2":    "isn't an amount",
		"tip":        "Type it like: tip 3.50",
		"tip 3 4":    "Type it like: tip 3.50",
		"tip 999999": "from $0.00 to $12.78",
	} {
		wantRefused(t, b, typed, says)
	}

	// Taking everything off leaves no bill, so a dollar tip goes to nothing.
	run(b, "tip 5")
	out = run(b, "remove 1", "remove 1")
	if tip := b.Draft().Order.Tip; tip.Value != 0 || !strings.Contains(out, "lowered to $0.00") {
		t.Errorf("with nothing in the order the tip is %+v:\n%s", tip, out)
	}
}

// One of the two codes at a time, with a message that says how to switch.
// A code that doesn't qualify stays on, and takes effect when it does.
func TestPromoCodes_D3_D4_D5(t *testing.T) {
	b, _ := startService(t).open()
	run(b, "add small", "qty 1 4") // exactly $20.00

	out := wantTotal(t, b, "promo save5", 2130)
	if !strings.Contains(out, "SAVE5 is on your order but isn't taking anything off yet. It needs an order over $20.00.") {
		t.Errorf("the customer wasn't told why SAVE5 isn't applied:\n%s", out)
	}
	// One topping takes it over $20.00, and the code takes effect by itself.
	out = wantTotal(t, b, "topping add 1 pepperoni", 1768)
	if strings.Contains(out, "isn't taking anything off") {
		t.Errorf("SAVE5 applies now, and the customer was told it doesn't:\n%s", out)
	}
	// Back under, and it stops again. The code is still on the order.
	out = wantTotal(t, b, "topping remove 1 pepperoni", 2130)
	if !strings.Contains(out, "isn't taking anything off") || len(b.Draft().Order.PromoCodes) != 1 {
		t.Errorf("after dropping back to $20.00:\n%s", out)
	}
	run(b, "topping add 1 pepperoni")

	wantRefused(t, b, "promo ilovepizza", "ILOVEPIZZA can't be used with SAVE5, which is on your order. SAVE5 stays. To switch, type promo remove and then promo ILOVEPIZZA.")
	wantRefused(t, b, "promo SAVE5", "SAVE5 is already on your order.")
	wantRefused(t, b, "promo freepizza", "FREEPIZZA isn't a promo code.")
	wantRefused(t, b, "promo remove ilovepizza", "ILOVEPIZZA isn't on your order.")
	wantRefused(t, b, "promo", "Type it like: promo SAVE5")
	wantRefused(t, b, "promo a b c", "Type it like: promo SAVE5")
	wantRefused(t, b, "promo save5 now", "Type it like: promo SAVE5")

	// Switching: take the one that's on off, then add the other.
	wantTotal(t, b, "promo remove", 2300)
	wantTotal(t, b, "promo  ILovePizza", 2070)
	wantTotal(t, b, "promo remove ilovepizza", 2300)
	wantRefused(t, b, "promo remove", "There's no promo code on your order.")
}

// A command that can't be done says why, and changes nothing.
func TestBadCommandsChangeNothing_O3_O6(t *testing.T) {
	b, _ := startService(t).open()
	wantRefused(t, b, "remove 1", "There's nothing in the order yet.")
	run(b, "add medium pepperoni", "add large")
	for typed, says := range map[string]string{
		"dance":                    `"dance" isn't something this can do. Type help`,
		"add":                      "Add what?",
		"add huge":                 `"huge" isn't a size or something on the menu`,
		"add pizza":                "What size of pizza? The sizes are small, medium, large.",
		"add pizza huge":           `"huge", which isn't a size. The sizes are small, medium and large.`,
		"add large anchovies":      `"anchovies" isn't a topping. The toppings are pepperoni, sausage, extra cheese`,
		"add large bacon bacon":    "bacon twice",
		"remove":                   "Type it like: remove <line>",
		"remove 3":                 `"3" isn't a line. The order has lines 1 to 2.`,
		"remove 0":                 "isn't a line",
		"remove one":               "isn't a line",
		"remove 1 2":               "Type it like: remove <line>",
		"size 1":                   "Type it like: size <line> <size>",
		"size 1 huge":              "isn't a size",
		"size 9 small":             "isn't a line",
		"qty 1":                    "Type it like: qty <line> <number>",
		"qty 1 0":                  "It has to be at least 1.",
		"qty 1 -3":                 "It has to be at least 1.",
		"qty 1 two":                `"two" isn't a whole number.`,
		"qty 1 1.5":                "isn't a whole number",
		"qty 1 500":                "over $1,000.00",
		"qty 1 99999999999999":     "over $1,000.00",
		"topping":                  "Type it like: topping add",
		"topping add 1":            "Type it like: topping add",
		"topping put 1 bacon":      "Type it like: topping add",
		"topping add 7 bacon":      "isn't a line",
		"topping add 1 pepperoni":  "Line 1 already has pepperoni. A topping goes on once.",
		"topping add 1 anchovies":  "isn't a topping",
		"topping remove 2 bacon":   "Line 2 doesn't have bacon.",
		"topping remove 1 anchovy": "isn't a topping",
	} {
		wantRefused(t, b, typed, says)
	}
	if got := b.Price().TotalCents; got != 2083 {
		t.Errorf("after all of that the total is %d, want 2083", got)
	}
	if b.Run(ctx, "   ") != "" {
		t.Error("an empty line said something")
	}
}

// The description is laid out like a receipt, and matches the order.
func TestReceipt_O4_P11(t *testing.T) {
	b, _ := startService(t).open()
	if got := b.Run(ctx, "describe"); got != "Nothing in the order yet.\n" {
		t.Errorf("an empty order reads %q", got)
	}
	run(b, "add medium pepperoni bacon", "qty 1 2", "add large", "promo ilovepizza", "tip 15%")
	want := `2 x Medium pizza                  $16.66
    pepperoni, bacon
1 x Large pizza                   $12.00
    no toppings

Subtotal                          $28.66
ILOVEPIZZA, 10% off               -$2.87
Tax, 6.5%                          $1.68
Tip, 15%                           $4.12
Total                             $31.59
`
	if got := b.Run(ctx, "print"); got != want {
		t.Errorf("the receipt is\n%s\nwant\n%s", got, want)
	}

	// A dollar tip, a code that isn't applied, and a list of toppings
	// long enough to wrap.
	run(b, "remove 1", "remove 1", "promo remove", "add small pepperoni sausage extra cheese onions black olives green peppers", "promo save5", "tip 1")
	want = `1 x Small pizza                    $7.40
    pepperoni, sausage, extra cheese,
    onions, black olives, green peppers

Subtotal                           $7.40
SAVE5, not applied: needs an order over $20.00
Tax, 6.5%                          $0.48
Tip                                $1.00
Total                              $8.88
SAVE5 is on your order but isn't taking anything off yet. It needs an order over $20.00.
`
	if got := b.Run(ctx, "show"); got != want {
		t.Errorf("the receipt is\n%s\nwant\n%s", got, want)
	}
	// Every amount on it is dollars and whole cents.
	for _, line := range strings.Split(want, "\n") {
		if i := strings.LastIndex(line, "$"); i >= 0 && !strings.Contains(line, "over $20.00") {
			if amount := line[i:]; len(amount) < 5 || amount[len(amount)-3] != '.' {
				t.Errorf("%q isn't dollars and whole cents", amount)
			}
		}
	}
}

// What the customer saw is what the restaurant charges.
func TestSend_P9_P10(t *testing.T) {
	s := startService(t)
	b, _ := s.open()
	run(b, "add medium pepperoni bacon", "qty 1 2", "add large", "promo ilovepizza", "tip 15%")
	shown := b.Price()
	out := b.Run(ctx, "send")
	d := b.Draft()
	if d.State != Placed || len(d.OrderID) != 36 || d.Status != order.NotStarted {
		t.Fatalf("after sending: %+v\n%s", d, out)
	}
	if !strings.Contains(out, "Your order ID is "+d.OrderID) || !strings.Contains(out, "The restaurant will charge $31.59") {
		t.Errorf("the customer was told:\n%s", out)
	}
	stored, err := s.store.Get(ctx, d.OrderID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored.Price, shown) {
		t.Errorf("the customer saw\n%+v\nand the restaurant charged\n%+v", shown, stored.Price)
	}
	for _, word := range []string{"print", "describe", "show", "receipt"} {
		if got := b.Run(ctx, word); !strings.HasSuffix(got, row("Total", 3159)+"\n") {
			t.Errorf("%s printed:\n%s", word, got)
		}
	}
	if out := b.Run(ctx, "send"); !strings.Contains(out, "already with the restaurant") {
		t.Errorf("sending again said:\n%s", out)
	}
	out = b.Run(ctx, "status")
	if !strings.Contains(out, "Order "+d.OrderID+" is Not Started.") || !strings.Contains(out, "M  Not Started") {
		t.Errorf("status said:\n%s", out)
	}
	if all, _ := s.store.List(ctx); len(all) != 1 {
		t.Errorf("%d orders, want 1", len(all))
	}
}

func TestAnEmptyOrderCantBeSent_O1(t *testing.T) {
	s := startService(t)
	b, _ := s.open()
	for _, before := range [][]string{nil, {"add small", "remove 1"}, {"promo save5", "tip none"}} {
		run(b, before...)
		out := b.Run(ctx, "send")
		if !strings.Contains(out, "This order can't be sent yet.") || !strings.Contains(out, "An order needs at least one item.") {
			t.Errorf("sending an empty order said:\n%s", out)
		}
		if b.Draft().State != Building {
			t.Errorf("the draft is %s", b.Draft().State)
		}
	}
	if all, _ := s.store.List(ctx); len(all) != 0 {
		t.Errorf("%d orders were made", len(all))
	}
	for _, typed := range []string{"status", "cancel"} {
		if out := b.Run(ctx, typed); !strings.Contains(out, "hasn't been sent") {
			t.Errorf("%s on an unsent order said:\n%s", typed, out)
		}
	}
}

// dropReplies lets requests reach the service and then loses the answers,
// the way a bad connection does.
type dropReplies struct {
	real http.RoundTripper
	left atomic.Int32
}

func (d *dropReplies) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := d.real.RoundTrip(r)
	if err == nil && r.Method != "GET" && d.left.Add(-1) >= 0 {
		res.Body.Close()
		return nil, errors.New("the connection timed out")
	}
	return res, err
}

// The customer sends, the restaurant gets the order, and the answer is
// lost. Sending again gets the same order back and never makes a second.
func TestRetryAfterATimeout_R1_R4(t *testing.T) {
	s := startService(t)
	b, path := s.open()
	bad := &dropReplies{real: http.DefaultTransport}
	b.client.HTTP.Transport = bad
	run(b, "add large pepperoni", "tip 2")
	key := b.Draft().Key

	bad.left.Store(2)
	out := b.Run(ctx, "send")
	if b.Draft().State != Sending || !strings.Contains(out, "No answer came back") || !strings.Contains(out, "It can't make a second order") {
		t.Fatalf("after a lost answer the draft is %s:\n%s", b.Draft().State, out)
	}
	// The restaurant does have it. The customer just doesn't know yet.
	if all, _ := s.store.List(ctx); len(all) != 1 {
		t.Fatalf("%d orders at the restaurant, want 1", len(all))
	}
	// Until it's known, the order can't be changed or thrown away.
	for _, typed := range []string{"add small", "remove 1", "tip 5", "promo save5", "qty 1 3"} {
		wantRefused(t, b, typed, "it can't be changed yet. Type send to try again.")
	}
	for typed, says := range map[string]string{"new": "Type send first", "cancel": "Type send first", "status": "Type send to try again"} {
		wantRefused(t, b, typed, says)
	}

	// The customer closes the terminal and comes back. The key is on disk.
	again, hello, err := Open(ctx, NewClient(s.url, 2*time.Second), path)
	if err != nil {
		t.Fatal(err)
	}
	again.client.HTTP.Transport = bad
	if again.Draft().Key != key || again.Draft().State != Sending || !strings.Contains(hello, "Type send to try again") {
		t.Fatalf("on coming back: %+v\n%s", again.Draft(), hello)
	}
	// A second lost answer, then one that gets through.
	if out := again.Run(ctx, "send"); again.Draft().State != Sending || !strings.Contains(out, "No answer came back") {
		t.Fatalf("after a second lost answer: %s\n%s", again.Draft().State, out)
	}
	out = again.Run(ctx, "send")
	all, _ := s.store.List(ctx)
	if len(all) != 1 {
		t.Fatalf("three sends made %d orders", len(all))
	}
	d := again.Draft()
	if d.State != Placed || d.OrderID != all[0].ID || all[0].Key != key || !strings.Contains(out, "Your order ID is "+all[0].ID) {
		t.Errorf("after the retry: %+v\n%s", d, out)
	}
	if all[0].Price.TotalCents != again.Price().TotalCents {
		t.Errorf("the customer sees %d and was charged %d", again.Price().TotalCents, all[0].Price.TotalCents)
	}
}

// The customer changes an order the restaurant has, until the kitchen starts it.
func TestChangingAPlacedOrder_L3_L5(t *testing.T) {
	s := startService(t)
	b, _ := s.open()
	run(b, "add large", "send")
	id := b.Draft().OrderID

	out := wantTotal(t, b, "add small bacon", 1869)
	if !strings.Contains(out, "The restaurant doesn't have these changes yet. Type send.") {
		t.Errorf("the customer wasn't told the change is unsent:\n%s", out)
	}
	wantTotal(t, b, "tip 10%", 2056)
	if out := b.Run(ctx, "send"); !strings.Contains(out, "Your changes are with the restaurant. The total is $20.56.") {
		t.Fatalf("sending the change said:\n%s", out)
	}
	stored, _ := s.store.Get(ctx, id)
	if stored.Price.TotalCents != 2056 || len(stored.Order.Lines) != 2 || b.Draft().Unsent {
		t.Errorf("the restaurant has %+v", stored.Price)
	}
	if all, _ := s.store.List(ctx); len(all) != 1 {
		t.Errorf("an update made a second order")
	}

	// A lost answer to an update is safe to send again.
	bad := &dropReplies{real: http.DefaultTransport}
	b.client.HTTP.Transport = bad
	run(b, "tip none")
	bad.left.Store(1)
	if out := b.Run(ctx, "send"); !strings.Contains(out, "Your changes weren't sent. Type send to try again.") || !b.Draft().Unsent {
		t.Errorf("a lost answer to an update said:\n%s", out)
	}
	if out := b.Run(ctx, "send"); !strings.Contains(out, "The total is $18.69.") {
		t.Errorf("the second try said:\n%s", out)
	}

	// The kitchen starts it. The customer's next change is refused by the
	// service, and after that the builder knows not to offer one.
	if _, _, err := s.store.Move(ctx, id, order.Started); err != nil {
		t.Fatal(err)
	}
	run(b, "tip 1")
	out = b.Run(ctx, "send")
	if !strings.Contains(out, "This order is Started, so it can no longer be changed.") || !strings.Contains(out, "A Started order can only move to Ready for Pickup.") {
		t.Errorf("an update after the start said:\n%s", out)
	}
	if b.Draft().Status != order.Started {
		t.Errorf("the builder thinks the order is %s", b.Draft().Status)
	}
	// The refused change is dropped, so the builder shows what the restaurant has.
	if !strings.Contains(out, "Your changes weren't made. Your order is back to what the restaurant has.") {
		t.Errorf("the customer wasn't told the change was dropped:\n%s", out)
	}
	if b.Draft().Unsent || b.Price().TotalCents != 1869 || !strings.Contains(b.Run(ctx, "print"), row("Total", 1869)) {
		t.Errorf("the builder still shows the refused change: total %d, unsent %v", b.Price().TotalCents, b.Draft().Unsent)
	}
	wantRefused(t, b, "add small", "Your order is Started, so it can no longer be changed. Type new to start another.")
	if out := b.Run(ctx, "cancel"); !strings.Contains(out, "This order is Started, so it can no longer be cancelled.") {
		t.Errorf("a cancel after the start said:\n%s", out)
	}
	if stored, _ := s.store.Get(ctx, id); stored.Price.TotalCents != 1869 || stored.Status != order.Started {
		t.Errorf("the restaurant's order changed: %+v", stored.Price)
	}

	// A new order gets a new key.
	oldKey := b.Draft().Key
	if out := b.Run(ctx, "new"); out != "A new order.\n" || b.Draft().Key == oldKey || b.Draft().State != Building || len(b.Draft().Order.Lines) != 0 {
		t.Errorf("new gave %q and %+v", out, b.Draft())
	}
}

func TestCancel_L3(t *testing.T) {
	s := startService(t)
	b, _ := s.open()
	run(b, "add medium", "send")
	id := b.Draft().OrderID
	out := b.Run(ctx, "cancel")
	if !strings.Contains(out, "Order "+id+" is cancelled. You won't be charged.") || b.Draft().Status != order.Cancelled {
		t.Errorf("cancel said:\n%s", out)
	}
	// Cancelling twice is safe.
	if out := b.Run(ctx, "cancel"); !strings.Contains(out, "is cancelled") {
		t.Errorf("cancelling again said:\n%s", out)
	}
	if stored, _ := s.store.Get(ctx, id); stored.Status != order.Cancelled {
		t.Errorf("the restaurant has it as %s", stored.Status)
	}
	wantRefused(t, b, "add small", "Your order is Cancelled, so it can no longer be changed.")
	if out := b.Run(ctx, "status"); !strings.Contains(out, "is Cancelled.") {
		t.Errorf("status said:\n%s", out)
	}
}

// The restaurant's menu changes after the customer started. The service
// refuses the old total, and the builder shows the new one before anything
// is ordered.
func TestTheMenuChanged_P10_M2(t *testing.T) {
	s := startService(t)
	b, _ := s.open()
	wantTotal(t, b, "add large", 1278)

	wire, _ := json.Marshal(mustMenu(t))
	dearer, err := menu.Parse([]byte(strings.Replace(string(wire), `"base_cents":1200`, `"base_cents":1400`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	s.useMenu(dearer)

	out := b.Run(ctx, "send")
	if !strings.Contains(out, "The restaurant's menu has changed since you started. Nothing was ordered.") || !strings.Contains(out, "Total $14.91") {
		t.Fatalf("after the menu changed, send said:\n%s", out)
	}
	if all, _ := s.store.List(ctx); len(all) != 0 || b.Draft().State != Building {
		t.Fatalf("%d orders were made and the draft is %s", len(all), b.Draft().State)
	}
	// Now the customer has seen $14.91, and sending again orders at that.
	if out := b.Run(ctx, "send"); !strings.Contains(out, "The restaurant will charge $14.91") {
		t.Errorf("the second send said:\n%s", out)
	}

	// The same thing on a change to a placed order says the change wasn't
	// sent. The order itself is still with the restaurant.
	s.useMenu(mustMenu(t))
	run(b, "tip 1")
	out = b.Run(ctx, "send")
	if !strings.Contains(out, "The restaurant's menu has changed since you started. Your changes weren't sent.") || strings.Contains(out, "Nothing was ordered") || !strings.Contains(out, "Total $13.78") {
		t.Errorf("after the menu changed, sending a change said:\n%s", out)
	}
	if out := b.Run(ctx, "send"); !strings.Contains(out, "Your changes are with the restaurant. The total is $13.78.") {
		t.Errorf("sending the change again said:\n%s", out)
	}
}

func mustMenu(t *testing.T) menu.Menu {
	t.Helper()
	m, err := menu.Default()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The order being built is on disk after every change.
func TestTheDraftSurvivesClosing_R4(t *testing.T) {
	s := startService(t)
	b, path := s.open()
	run(b, "add large bacon", "promo ilovepizza", "tip 2.50")
	want := b.Draft()

	again, hello, err := Open(ctx, NewClient(s.url, time.Second), path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Draft().Order, want.Order) || again.Draft().Key != want.Key || again.Price().TotalCents != b.Price().TotalCents {
		t.Errorf("came back as %+v, want %+v", again.Draft(), want)
	}
	if !strings.Contains(hello, "Picking up your saved order.") || !strings.Contains(hello, "Total "+dollars(b.Price().TotalCents)) {
		t.Errorf("on coming back the customer saw:\n%s", hello)
	}
	// No half-written file is left behind.
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a temporary file is still there: %v", err)
	}
	// A placed order says so when the builder is opened again.
	run(again, "send")
	_, hello, _ = Open(ctx, NewClient(s.url, time.Second), path)
	if !strings.Contains(hello, "Your order "+again.Draft().OrderID+" is with the restaurant.") {
		t.Errorf("with a placed order the customer saw:\n%s", hello)
	}
}

func TestOpenWhenThingsAreWrong(t *testing.T) {
	// The service isn't running, and there's no saved order to fall back on.
	_, _, err := Open(ctx, NewClient("http://127.0.0.1:1", 200*time.Millisecond), filepath.Join(t.TempDir(), "draft.json"))
	if err == nil || !strings.Contains(err.Error(), "Is the order service running?") {
		t.Errorf("with no service, Open gave %v", err)
	}
	// A saved order that's been damaged is refused, not guessed at.
	s := startService(t)
	for name, contents := range map[string]string{"not JSON": "pizza", "no menu": `{"state":"building","key":"k","order":{"lines":[]}}`} {
		path := filepath.Join(t.TempDir(), "draft.json")
		os.WriteFile(path, []byte(contents), 0o600)
		if _, _, err := Open(ctx, NewClient(s.url, time.Second), path); err == nil || !strings.Contains(err.Error(), "can't be read") {
			t.Errorf("a draft that's %s gave %v", name, err)
		}
	}
	// A draft that can't be saved says so, and the order doesn't change.
	b, path := s.open()
	b.path = filepath.Join(path, "under-a-file", "draft.json")
	wantRefused(t, b, "add small", "not a directory")
	if out := run(b, "send"); !strings.Contains(out, "This order can't be sent yet.") {
		t.Errorf("send said:\n%s", out)
	}
	// A service that answers with something that isn't its own error shape.
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "teapot", 418) }))
	defer odd.Close()
	if _, err := NewClient(odd.URL, time.Second).Get(ctx, "x"); err == nil || !strings.Contains(err.Error(), "418") {
		t.Errorf("an odd answer gave %v", err)
	}
}

func TestHelpAndMenu(t *testing.T) {
	b, _ := startService(t).open()
	if out := b.Run(ctx, "help"); !strings.Contains(out, "add <size> [toppings]") || !strings.Contains(out, "promo remove") {
		t.Errorf("help said:\n%s", out)
	}
	out := b.Run(ctx, "menu")
	for _, want := range []string{"small pizza  $5.00", "large pizza  $12.00", "Basic toppings, 8% of the base price each: pepperoni, sausage, extra cheese",
		"Premium toppings, 11% of the base price each: bacon", "Promo code SAVE5: $5.00 off", "Promo code ILOVEPIZZA: 10% off", "Tax is 6.5%."} {
		if !strings.Contains(out, want) {
			t.Errorf("the menu doesn't say %q:\n%s", want, out)
		}
	}
}

// An item with no sizes is added by its own name, and prices like any other.
func TestAnItemWithoutSizes_M3(t *testing.T) {
	s := startService(t)
	wire, _ := json.Marshal(mustMenu(t))
	m, err := menu.Parse([]byte(strings.Replace(string(wire), `"items":[`, `"items":[{"id":"calzone","name":"calzone","base_cents":900},`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	s.useMenu(m)
	b, _ := s.open()
	wantTotal(t, b, "add calzone pepperoni", 1035) // $9.00 + $0.72, tax 63.18 cents
	wantRefused(t, b, "size 1 large", "It doesn't come in sizes.")
	if out := b.Run(ctx, "describe"); !strings.Contains(out, row("1 x Calzone", 972)) {
		t.Errorf("the receipt reads:\n%s", out)
	}
	if out := b.Run(ctx, "menu"); !strings.Contains(out, "calzone  $9.00") {
		t.Errorf("the menu reads:\n%s", out)
	}
	if out := b.Run(ctx, "send"); !strings.Contains(out, "The restaurant will charge $10.35") {
		t.Errorf("send said:\n%s", out)
	}
}

// The restaurant lists the orders that have come in, and moves one forward
// by the ID the list shows.
func TestKitchen_L2_L3(t *testing.T) {
	s := startService(t)
	c := NewClient(s.url, time.Second)
	kitchen := func(args ...string) (string, error) { return Kitchen(ctx, c, args) }

	if out, err := kitchen("list"); err != nil || out != "No orders have been sent in yet.\n" {
		t.Errorf("an empty list gave %q, %v", out, err)
	}
	b, _ := s.open()
	run(b, "add medium pepperoni bacon", "qty 1 2", "add large", "send")
	id := b.Draft().OrderID

	out, err := kitchen("list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{id + "  Not Started", "$30.52", "2 x Medium pizza: pepperoni, bacon", "1 x Large pizza: no toppings"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list doesn't show %q:\n%s", want, out)
		}
	}
	// The ID comes from the list.
	listed := strings.Fields(out)[0]
	if listed != id {
		t.Fatalf("the list starts with %q, want the order's ID", listed)
	}

	if _, err := kitchen("ready", listed); err == nil || !strings.Contains(err.Error(), "A Not Started order can only move to Started or Cancelled.") {
		t.Errorf("skipping a step gave %v", err)
	}
	for word, label := range map[string]string{"start": "Started"} {
		if out, err := kitchen(word, listed); err != nil || out != "Order "+id+" is "+label+".\n" {
			t.Errorf("%s gave %q, %v", word, out, err)
		}
	}
	// The customer sees it.
	if out := b.Run(ctx, "status"); !strings.Contains(out, "is Started.") || !strings.Contains(out, "M  Started") {
		t.Errorf("the customer's status says:\n%s", out)
	}
	if out, err := kitchen("ready", listed); err != nil || !strings.Contains(out, "is Ready for Pickup.") {
		t.Errorf("ready gave %q, %v", out, err)
	}
	if out, err := kitchen("delivered", listed); err != nil || !strings.Contains(out, "is Delivered.") {
		t.Errorf("delivered gave %q, %v", out, err)
	}
	if out, _ := kitchen("list"); !strings.Contains(out, id+"  Delivered") {
		t.Errorf("the list now reads:\n%s", out)
	}

	if _, err := kitchen("start", order.NewID()); err == nil || !strings.Contains(err.Error(), "No order has that ID.") {
		t.Errorf("a made-up ID gave %v", err)
	}
	for _, args := range [][]string{{"cancel", id}, {"start"}, {"list", "all"}, {"burn", id}} {
		if _, err := kitchen(args...); err == nil || !strings.Contains(err.Error(), "That isn't one of the restaurant's commands.") {
			t.Errorf("kitchen %v gave %v", args, err)
		}
	}
	if out, err := kitchen(); err != nil || out != KitchenHelp {
		t.Errorf("no command gave %q, %v", out, err)
	}
	down := NewClient("http://127.0.0.1:1", 200*time.Millisecond)
	for _, args := range [][]string{{"list"}, {"start", id}} {
		if _, err := Kitchen(ctx, down, args); err == nil || !strings.Contains(err.Error(), "Is it running?") {
			t.Errorf("with no service, kitchen %v gave %v", args, err)
		}
	}
}
