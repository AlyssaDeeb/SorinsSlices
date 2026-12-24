package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/store"
)

// service is the real router over HTTP on a real SQLite file.
type service struct {
	t     *testing.T
	url   string
	store *store.Store
	logs  *bytes.Buffer
}

func start(t *testing.T) *service {
	t.Helper()
	m, err := menu.Default()
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 1, 2, 18, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(time.Millisecond)
		return clock
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "slices.db"), now)
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	srv := httptest.NewServer(New(m, st, slog.New(slog.NewJSONHandler(logs, nil)), now).Handler())
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &service{t: t, url: srv.URL, store: st, logs: &logs.buf}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// answer is what came back from one call.
type answer struct {
	Status int
	Order  OrderResponse
	Err    Error
	Raw    string
}

// history reads an order's history from its own route.
func (s *service) history(id string) OrderHistory {
	s.t.Helper()
	a := s.call("GET", "/api/v1/orders/"+id+"/history", "", nil)
	if a.Status != 200 {
		s.t.Fatalf("the history gave %d: %s", a.Status, a.Raw)
	}
	var h OrderHistory
	if err := json.Unmarshal([]byte(a.Raw), &h); err != nil {
		s.t.Fatal(err)
	}
	return h
}

// call makes one request. body is sent as it is when it's a string, and as
// JSON otherwise.
func (s *service) call(method, path, key string, body any) answer {
	s.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		wire, _ := json.Marshal(b)
		r = bytes.NewReader(wire)
	}
	req, _ := http.NewRequest(method, s.url+path, r)
	if key != "" {
		req.Header.Set(KeyHeader, key)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	a := answer{Status: res.StatusCode, Raw: string(raw)}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		s.t.Errorf("%s %s answered with %q, want JSON", method, path, ct)
	}
	if res.StatusCode >= 400 {
		var e ErrorResponse
		if err := json.Unmarshal(raw, &e); err != nil {
			s.t.Fatalf("%s %s gave an error that isn't the error shape: %s", method, path, raw)
		}
		a.Err = e.Error
	} else {
		json.Unmarshal(raw, &a.Order)
	}
	return a
}

// The README's example order. Its total is $31.59.
func example() map[string]any {
	return map[string]any{
		"lines": []any{
			map[string]any{"item": "pizza", "size": "medium", "quantity": 2, "toppings": []any{"pepperoni", "bacon"}},
			map[string]any{"item": "pizza", "size": "large", "quantity": 1, "toppings": []any{}},
		},
		"promo_codes":       []any{"ILOVEPIZZA"},
		"tip":               map[string]any{"mode": "percent", "value": 15},
		"shown_total_cents": 3159,
	}
}

func with(o map[string]any, k string, v any) map[string]any {
	o[k] = v
	return o
}

func (s *service) place() OrderResponse {
	s.t.Helper()
	a := s.call("POST", "/api/v1/orders", order.NewID(), example())
	if a.Status != 201 {
		s.t.Fatalf("placing the example order gave %d: %s", a.Status, a.Raw)
	}
	return a.Order
}

func (s *service) advance(id, to string) answer {
	return s.call("POST", "/api/v1/kitchen/orders/"+id+"/advance", "", map[string]any{"to": to})
}

func (a answer) refused(t *testing.T, status int, code, says string) {
	t.Helper()
	if a.Status != status || a.Err.Code != code {
		t.Fatalf("got %d %s, want %d %s: %s", a.Status, a.Err.Code, status, code, a.Raw)
	}
	all := a.Err.Message + " " + strings.Join(a.Err.Details, " ")
	if !strings.Contains(all, says) {
		t.Fatalf("the error says %q, want it to say %q", all, says)
	}
	if a.Err.Details == nil {
		t.Fatalf("the error has no details list: %s", a.Raw)
	}
}

// The service prices the order itself, and its amounts are the charge.
func TestSendAnOrder_P9(t *testing.T) {
	s := start(t)
	a := s.call("POST", "/api/v1/orders", "key-1", example())
	if a.Status != 201 {
		t.Fatalf("got %d: %s", a.Status, a.Raw)
	}
	o := a.Order
	if len(o.ID) != 36 || o.Status != order.NotStarted || o.StatusLabel != "Not Started" {
		t.Errorf("order = %+v", o)
	}
	p := o.Price
	if p.SubtotalCents != 2866 || p.DiscountCents != 287 || p.TaxCents != 168 || p.TipCents != 412 || p.TotalCents != 3159 {
		t.Errorf("price = %+v", p)
	}
	if strings.Contains(a.Raw, "history") {
		t.Errorf("an order carries its history: %s", a.Raw)
	}
	got := s.call("GET", "/api/v1/orders/"+o.ID, "", nil)
	if got.Status != 200 || got.Order.ID != o.ID || got.Order.Price.TotalCents != 3159 || len(got.Order.Order.Lines) != 2 {
		t.Errorf("reading it back gave %d: %s", got.Status, got.Raw)
	}
}

// The builder sends the total it showed. The service refuses any other.
func TestTotalHasToMatch_P10(t *testing.T) {
	s := start(t)
	for _, shown := range []int{3158, 3160, 0, 2866} {
		a := s.call("POST", "/api/v1/orders", order.NewID(), with(example(), "shown_total_cents", shown))
		a.refused(t, 409, CodeTotalMismatch, "The total is now $31.59.")
	}
	a := s.call("POST", "/api/v1/orders", order.NewID(), with(example(), "shown_total_cents", nil))
	a.refused(t, 422, CodeBadRequest, "shown_total_cents")
	if all, _ := s.store.List(t.Context()); len(all) != 0 {
		t.Errorf("%d orders were saved", len(all))
	}
	// The same goes for an update.
	o := s.place()
	s.call("PUT", "/api/v1/orders/"+o.ID, "", with(example(), "shown_total_cents", 1)).refused(t, 409, CodeTotalMismatch, "$0.01")
}

// Sending again with the same key returns the same order. It never makes
// a second one.
func TestRetryWithTheSameKey_R1(t *testing.T) {
	s := start(t)
	first := s.call("POST", "/api/v1/orders", "key-1", example())
	if first.Status != 201 {
		t.Fatal(first.Raw)
	}
	for i := 0; i < 3; i++ {
		again := s.call("POST", "/api/v1/orders", "key-1", example())
		if again.Status != 200 || again.Order.ID != first.Order.ID {
			t.Fatalf("retry %d gave %d and order %s", i+1, again.Status, again.Order.ID)
		}
	}
	// Still the same order once the kitchen has started it.
	s.advance(first.Order.ID, "started")
	again := s.call("POST", "/api/v1/orders", "key-1", example())
	if again.Status != 200 || again.Order.ID != first.Order.ID || again.Order.Status != order.Started {
		t.Errorf("a retry after a start gave %d: %s", again.Status, again.Raw)
	}
	if all, _ := s.store.List(t.Context()); len(all) != 1 {
		t.Errorf("%d orders, want 1", len(all))
	}
}

// Many sends with one key at the same moment still make one order.
func TestSameKeyAtTheSameMoment_R2(t *testing.T) {
	s := start(t)
	const senders = 12
	answers := make([]answer, senders)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Add(1)
		go func(i int) { defer wg.Done(); answers[i] = s.call("POST", "/api/v1/orders", "one-key", example()) }(i)
	}
	wg.Wait()
	made := 0
	for i, a := range answers {
		if a.Status == 201 {
			made++
		} else if a.Status != 200 {
			t.Errorf("sender %d got %d: %s", i+1, a.Status, a.Raw)
		}
		if a.Order.ID != answers[0].Order.ID {
			t.Errorf("sender %d got order %s and sender 1 got %s", i+1, a.Order.ID, answers[0].Order.ID)
		}
	}
	if all, _ := s.store.List(t.Context()); made != 1 || len(all) != 1 {
		t.Errorf("%d sends were told 'made' and %d orders are stored, want 1 and 1", made, len(all))
	}
}

// An order moves through every status, one step at a time.
func TestTheWholeLifecycle_L1_L2(t *testing.T) {
	s := start(t)
	o := s.place()
	for _, to := range []order.Status{order.Started, order.ReadyForPickup, order.Delivered} {
		a := s.advance(o.ID, string(to))
		if a.Status != 200 || a.Order.Status != to {
			t.Fatalf("moving to %s gave %d: %s", to, a.Status, a.Raw)
		}
	}
	got := s.call("GET", "/api/v1/orders/"+o.ID, "", nil).Order
	if got.Status != order.Delivered || got.StatusLabel != "Delivered" {
		t.Errorf("at the end: %s", got.Status)
	}
	list := s.call("GET", "/api/v1/kitchen/orders", "", nil)
	var all OrderList
	json.Unmarshal([]byte(list.Raw), &all)
	if list.Status != 200 || len(all.Orders) != 1 || all.Orders[0].ID != o.ID {
		t.Errorf("the kitchen's list: %s", list.Raw)
	}
}

// A move that isn't allowed is refused, and the answer names the ones that are.
func TestHistory_L7(t *testing.T) {
	s := start(t)
	o := s.place()
	if h := s.history(o.ID); len(h.History) != 1 || h.History[0].Status != order.NotStarted || h.History[0].At.IsZero() {
		t.Errorf("a new order's history = %+v", h)
	}
	moves := []order.Status{order.Started, order.ReadyForPickup, order.Delivered}
	for _, to := range moves {
		s.advance(o.ID, string(to))
	}
	// A refused move and a repeated one save nothing.
	s.advance(o.ID, string(order.Started))
	s.advance(o.ID, string(order.Delivered))
	h := s.history(o.ID)
	if h.ID != o.ID || h.Status != order.Delivered || h.StatusLabel != "Delivered" || len(h.History) != 4 {
		t.Fatalf("history = %+v", h)
	}
	for i, want := range append([]order.Status{order.NotStarted}, moves...) {
		if h.History[i].Status != want {
			t.Errorf("row %d is %s, want %s", i+1, h.History[i].Status, want)
		}
		if i > 0 && !h.History[i].At.After(h.History[i-1].At) {
			t.Errorf("row %d isn't after row %d", i+1, i)
		}
	}
	if a := s.call("GET", "/api/v1/orders/nope/history", "", nil); a.Status != 404 || a.Err.Code != CodeNotFound {
		t.Errorf("an unknown order's history gave %d: %s", a.Status, a.Raw)
	}
}

func TestMovesThatArentAllowed_L2_L3_L4(t *testing.T) {
	s := start(t)

	o := s.place()
	s.advance(o.ID, "ready_for_pickup").refused(t, 409, CodeNotAllowed, "A Not Started order can only move to Started or Cancelled.")
	s.advance(o.ID, "delivered").refused(t, 409, CodeNotAllowed, "This order is Not Started, so it can't be moved to Delivered.")

	s.advance(o.ID, "started")
	s.advance(o.ID, "delivered").refused(t, 409, CodeNotAllowed, "A Started order can only move to Ready for Pickup.")
	s.call("POST", "/api/v1/orders/"+o.ID+"/cancel", "", nil).refused(t, 409, CodeNotAllowed, "This order is Started, so it can no longer be cancelled.")
	s.call("PUT", "/api/v1/orders/"+o.ID, "", example()).refused(t, 409, CodeNotAllowed, "This order is Started, so it can no longer be changed.")

	s.advance(o.ID, "ready_for_pickup")
	s.call("POST", "/api/v1/orders/"+o.ID+"/cancel", "", nil).refused(t, 409, CodeNotAllowed, "A Ready for Pickup order can only move to Delivered.")
	s.advance(o.ID, "started").refused(t, 409, CodeNotAllowed, "Ready for Pickup")

	s.advance(o.ID, "delivered")
	s.call("POST", "/api/v1/orders/"+o.ID+"/cancel", "", nil).refused(t, 409, CodeNotAllowed, "A Delivered order is final.")
	s.advance(o.ID, "started").refused(t, 409, CodeNotAllowed, "A Delivered order is final.")

	// A cancelled order goes nowhere either.
	c := s.place()
	if a := s.call("POST", "/api/v1/orders/"+c.ID+"/cancel", "", nil); a.Status != 200 || a.Order.Status != order.Cancelled {
		t.Fatalf("cancelling gave %d: %s", a.Status, a.Raw)
	}
	s.advance(c.ID, "started").refused(t, 409, CodeNotAllowed, "A Cancelled order is final.")
	s.call("PUT", "/api/v1/orders/"+c.ID, "", example()).refused(t, 409, CodeNotAllowed, "This order is Cancelled, so it can no longer be changed.")

	// The kitchen can't cancel, and can't make up a status.
	k := s.place()
	s.advance(k.ID, "cancelled").refused(t, 422, CodeBadRequest, "The kitchen can move an order to started, ready_for_pickup, delivered.")
	s.advance(k.ID, "burnt").refused(t, 422, CodeBadRequest, `"burnt" isn't a status`)
	if got := s.call("GET", "/api/v1/orders/"+k.ID, "", nil).Order.Status; got != order.NotStarted {
		t.Errorf("after two refused moves the order is %s", got)
	}
}

// Doing the same thing twice is safe, for every call that changes an order.
func TestRepeatingAMove_R5(t *testing.T) {
	s := start(t)
	o := s.place()
	first := s.advance(o.ID, "started")
	again := s.advance(o.ID, "started")
	if again.Status != 200 || again.Raw != first.Raw {
		t.Errorf("starting twice:\n%s\n%s", first.Raw, again.Raw)
	}
	c := s.place()
	first = s.call("POST", "/api/v1/orders/"+c.ID+"/cancel", "", nil)
	again = s.call("POST", "/api/v1/orders/"+c.ID+"/cancel", "", nil)
	if again.Status != 200 || again.Raw != first.Raw {
		t.Errorf("cancelling twice:\n%s\n%s", first.Raw, again.Raw)
	}
	u := s.place()
	smaller := map[string]any{"lines": []any{map[string]any{"item": "pizza", "size": "small", "quantity": 1}}, "shown_total_cents": 533}
	first = s.call("PUT", "/api/v1/orders/"+u.ID, "", smaller)
	again = s.call("PUT", "/api/v1/orders/"+u.ID, "", smaller)
	if first.Status != 200 || again.Status != 200 || again.Order.Price.TotalCents != 533 || len(s.history(u.ID).History) != 1 {
		t.Errorf("updating twice gave %d then %d: %s", first.Status, again.Status, again.Raw)
	}
}

// The customer changes an order before the kitchen starts it, tip and all.
func TestUpdateAnOrder_L3_L5_T6(t *testing.T) {
	s := start(t)
	o := s.place()
	change := map[string]any{
		"lines":             []any{map[string]any{"item": "pizza", "size": "large", "quantity": 2, "toppings": []any{}}},
		"promo_codes":       []any{"save5"},
		"tip":               map[string]any{"mode": "dollars", "value": 300},
		"shown_total_cents": 2324, // $24.00 - $5.00 = $19.00, tax $1.24 (123.5 cents, up), tip $3.00
	}
	a := s.call("PUT", "/api/v1/orders/"+o.ID, "", change)
	if a.Status != 200 {
		t.Fatalf("got %d: %s", a.Status, a.Raw)
	}
	p := a.Order.Price
	if p.SubtotalCents != 2400 || p.DiscountCents != 500 || p.TaxCents != 124 || p.TipCents != 300 || p.TotalCents != 2324 {
		t.Errorf("the service's price after the update: %+v", p)
	}
	if a.Order.Order.PromoCodes[0] != "SAVE5" || a.Order.Order.Tip.Mode != order.TipDollars {
		t.Errorf("the order after the update: %+v", a.Order.Order)
	}
}

// A cancel and a kitchen start arrive together over HTTP. One wins.
func TestCancelAgainstStart_L8(t *testing.T) {
	s := start(t)
	for i := 0; i < 40; i++ {
		o := s.place()
		var cancel, begin answer
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); cancel = s.call("POST", "/api/v1/orders/"+o.ID+"/cancel", "", nil) }()
		go func() { defer wg.Done(); begin = s.advance(o.ID, "started") }()
		wg.Wait()

		now := s.call("GET", "/api/v1/orders/"+o.ID, "", nil).Order
		switch {
		case cancel.Status == 200 && begin.Status == 409:
			begin.refused(t, 409, CodeNotAllowed, "This order is Cancelled, so it can't be moved to Started.")
			if now.Status != order.Cancelled {
				t.Fatalf("round %d: the cancel won and the order is %s", i, now.Status)
			}
		case begin.Status == 200 && cancel.Status == 409:
			cancel.refused(t, 409, CodeNotAllowed, "This order is Started, so it can no longer be cancelled.")
			if now.Status != order.Started {
				t.Fatalf("round %d: the start won and the order is %s", i, now.Status)
			}
		default:
			t.Fatalf("round %d: the cancel got %d and the start got %d", i, cancel.Status, begin.Status)
		}
	}
}

// Each kind of error, caught by a request that causes it.
func TestEachKindOfError_A2_O5_P12_R3_T7(t *testing.T) {
	s := start(t)
	o := s.call("POST", "/api/v1/orders", "used-key", example()).Order
	line := func(l map[string]any) map[string]any {
		return map[string]any{"lines": []any{l}, "shown_total_cents": 0}
	}
	cases := []struct {
		name         string
		method, path string
		key          string
		body         any
		status       int
		code, says   string
	}{
		{"an address that isn't there", "GET", "/api/v2/orders", "", nil, 404, CodeNotFound, "nothing at that address"},
		{"the wrong method", "DELETE", "/api/v1/orders/" + o.ID, "", nil, 404, CodeNotFound, "nothing at that address"},
		{"an order that isn't there", "GET", "/api/v1/orders/" + order.NewID(), "", nil, 404, CodeNotFound, "No order has that ID."},
		{"updating one that isn't there", "PUT", "/api/v1/orders/nope", "", example(), 404, CodeNotFound, "No order has that ID."},
		{"cancelling one that isn't there", "POST", "/api/v1/orders/nope/cancel", "", nil, 404, CodeNotFound, "No order has that ID."},
		{"advancing one that isn't there", "POST", "/api/v1/kitchen/orders/nope/advance", "", map[string]any{"to": "started"}, 404, CodeNotFound, "No order has that ID."},
		{"no retry key", "POST", "/api/v1/orders", "", example(), 422, CodeMissingKey, "Idempotency-Key"},
		{"the key used for a different order", "POST", "/api/v1/orders", "used-key", with(example(), "promo_codes", []any{}), 409, CodeKeyReused, "different order"},
		{"no body", "POST", "/api/v1/orders", "k", nil, 422, CodeBadRequest, "no body"},
		{"a body that isn't JSON", "POST", "/api/v1/orders", "k", "two large pizzas please", 422, CodeBadRequest, "isn't JSON"},
		{"something after the JSON", "POST", "/api/v1/orders", "k", `{"lines":[]} {"lines":[]}`, 422, CodeBadRequest, "after its JSON"},
		{"a field that isn't known", "POST", "/api/v1/orders", "k", with(example(), "free", true), 422, CodeBadRequest, `unknown field "free"`},
		{"a quantity in words", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "small", "quantity": "two"}), 422, CodeBadRequest, "is the wrong kind of value. It has to be a whole number, and it was string."},
		{"a quantity with a fraction", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "small", "quantity": 1.5}), 422, CodeBadRequest, "a whole number"},
		{"a total with a fraction", "POST", "/api/v1/orders", "k", with(example(), "shown_total_cents", 31.59), 422, CodeBadRequest, "a whole number"},
		{"a total as text", "POST", "/api/v1/orders", "k", with(example(), "shown_total_cents", "$31.59"), 422, CodeBadRequest, "a whole number"},
		{"a tip amount as text", "POST", "/api/v1/orders", "k", with(example(), "tip", map[string]any{"mode": "dollars", "value": "3.00"}), 422, CodeBadRequest, "a whole number"},
		{"a tip that's a letter", "POST", "/api/v1/orders", "k", with(example(), "tip", "x"), 422, CodeBadRequest, "an object"},
		{"toppings that aren't a list", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "small", "quantity": 1, "toppings": "bacon"}), 422, CodeBadRequest, "a list"},
		{"a size that's a number", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": 12, "quantity": 1}), 422, CodeBadRequest, "text"},
		{"an empty order", "POST", "/api/v1/orders", "k", map[string]any{"lines": []any{}, "shown_total_cents": 0}, 422, CodeInvalidOrder, "An order needs at least one item."},
		{"an order with no lines field", "POST", "/api/v1/orders", "k", map[string]any{"shown_total_cents": 0}, 422, CodeInvalidOrder, "at least one item"},
		{"a size that isn't there", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "huge", "quantity": 1}), 422, CodeInvalidOrder, "The sizes are small, medium and large."},
		{"a topping that isn't there", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "small", "quantity": 1, "toppings": []any{"anchovies"}}), 422, CodeInvalidOrder, "isn't a topping"},
		{"a topping twice", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "small", "quantity": 1, "toppings": []any{"bacon", "bacon"}}), 422, CodeInvalidOrder, "bacon twice"},
		{"a quantity of zero", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "small", "quantity": 0}), 422, CodeInvalidOrder, "at least 1"},
		{"an order over the limit", "POST", "/api/v1/orders", "k", line(map[string]any{"item": "pizza", "size": "small", "quantity": 201}), 422, CodeInvalidOrder, "over $1,000.00"},
		{"both codes", "POST", "/api/v1/orders", "k", with(example(), "promo_codes", []any{"ILOVEPIZZA", "SAVE5"}), 422, CodeInvalidOrder, "SAVE5 can't be used with ILOVEPIZZA."},
		{"a code that isn't there", "POST", "/api/v1/orders", "k", with(example(), "promo_codes", []any{"FREE"}), 422, CodeInvalidOrder, `"FREE" isn't a promo code.`},
		{"a tip over the bill", "POST", "/api/v1/orders", "k", with(example(), "tip", map[string]any{"mode": "dollars", "value": 2748}), 422, CodeInvalidOrder, "from $0.00 to $27.47"},
		{"a tip over 100%", "POST", "/api/v1/orders", "k", with(example(), "tip", map[string]any{"mode": "percent", "value": 101}), 422, CodeInvalidOrder, "from 0% to 100%"},
		{"a negative tip", "POST", "/api/v1/orders", "k", with(example(), "tip", map[string]any{"mode": "dollars", "value": -1}), 422, CodeInvalidOrder, "outside the range"},
		{"an update that's wrong", "PUT", "/api/v1/orders/" + o.ID, "", line(map[string]any{"item": "calzone", "quantity": 1}), 422, CodeInvalidOrder, "isn't on the menu"},
		{"an advance with no body", "POST", "/api/v1/kitchen/orders/" + o.ID + "/advance", "", nil, 422, CodeBadRequest, "no body"},
		{"an advance to a number", "POST", "/api/v1/kitchen/orders/" + o.ID + "/advance", "", map[string]any{"to": 2}, 422, CodeBadRequest, "text"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s.call(c.method, c.path, c.key, c.body).refused(t, c.status, c.code, c.says)
		})
	}
	// None of that saved or changed anything.
	if all, _ := s.store.List(t.Context()); len(all) != 1 || all[0].Price.TotalCents != 3159 || all[0].Status != order.NotStarted {
		t.Errorf("after every refusal the store holds %d orders", len(all))
	}
}

func TestMenuIsServed_M2(t *testing.T) {
	s := start(t)
	a := s.call("GET", "/api/v1/menu", "", nil)
	if a.Status != 200 {
		t.Fatal(a.Raw)
	}
	// What's served is a menu the builder can load and check.
	m, err := menu.Parse([]byte(a.Raw))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := menu.Default()
	if len(m.Toppings) != len(want.Toppings) || m.TaxRateBP != want.TaxRateBP || m.MaxSubtotalCents != want.MaxSubtotalCents {
		t.Errorf("the menu served isn't the menu loaded: %+v", m)
	}
}

// The definition lists every route the server runs, and nothing else.
func TestDefinitionMatchesTheRoutes_A1_A3_A4(t *testing.T) {
	s := start(t)
	a := s.call("GET", "/api/v1/openapi.json", "", nil)
	var doc struct {
		OpenAPI string `json:"openapi"`
		Paths   map[string]map[string]struct {
			Summary   string                    `json:"summary"`
			Responses map[string]map[string]any `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal([]byte(a.Raw), &doc); err != nil || a.Status != 200 || doc.OpenAPI != "3.1.0" {
		t.Fatalf("got %d, %v: %.200s", a.Status, err, a.Raw)
	}
	count := 0
	for _, methods := range doc.Paths {
		count += len(methods)
	}
	if count != len(Routes) {
		t.Errorf("the definition has %d routes and the server has %d", count, len(Routes))
	}
	for _, r := range Routes {
		if !strings.HasPrefix(r.Path, "/api/v1/") {
			t.Errorf("%s isn't under /api/v1/", r.Path)
		}
		if (r.Who == Kitchen) != strings.HasPrefix(r.Path, "/api/v1/kitchen/") {
			t.Errorf("%s is for %s", r.Path, r.Who)
		}
		op, ok := doc.Paths[r.Path][strings.ToLower(r.Method)]
		if !ok || op.Summary != r.Summary || len(op.Responses) != len(r.Statuses) {
			t.Errorf("%s %s is in the definition as %+v", r.Method, r.Path, op)
		}
	}
	for _, want := range []string{`"shown_total_cents"`, `"Idempotency-Key"`, `"ready_for_pickup"`, `"date-time"`, `"base_cents"`, `"promo_codes"`} {
		if !strings.Contains(a.Raw, want) {
			t.Errorf("the definition doesn't mention %s", want)
		}
	}
}

// A failure on our side is a 500 in the same shape, logged at error level.
func TestAFailureOnOurSide_A2_A6(t *testing.T) {
	s := start(t)
	o := s.place()
	s.store.Close()
	s.call("GET", "/api/v1/orders/"+o.ID, "", nil).refused(t, 500, CodeInternal, "Nothing was changed.")
	s.call("POST", "/api/v1/orders", "k", example()).refused(t, 500, CodeInternal, "our side")
	s.call("GET", "/api/v1/kitchen/orders", "", nil).refused(t, 500, CodeInternal, "our side")
	logs := s.logs.String()
	if !strings.Contains(logs, `"level":"ERROR"`) || !strings.Contains(logs, `"status":500`) || !strings.Contains(logs, `"order_id":"`+o.ID+`"`) {
		t.Errorf("the logs don't show the failure:\n%s", logs)
	}
	if !strings.Contains(logs, `"msg":"status changed"`) || !strings.Contains(logs, `"route":"/api/v1/orders"`) {
		t.Errorf("the logs don't show the order being placed:\n%s", logs)
	}
}
