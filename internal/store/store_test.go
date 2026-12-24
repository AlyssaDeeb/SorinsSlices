package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/pricing"
)

var ctx = context.Background()

// clock is a clock a test controls. Each reading is one second later.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

// open makes a real SQLite database in a folder the test cleans up.
func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "slices.db")
	c := &clock{t: time.Date(2026, 1, 2, 18, 0, 0, 0, time.UTC)}
	s, err := Open(path, c.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

// priced is an order and its price from the real menu.
func priced(t *testing.T, o order.Order) (order.Order, pricing.Price) {
	t.Helper()
	m, err := menu.Default()
	if err != nil {
		t.Fatal(err)
	}
	p := pricing.Calculate(m, o)
	if len(p.Problems) > 0 {
		t.Fatalf("the test's order has problems: %+v", p.Problems)
	}
	return o, p
}

func example() order.Order {
	return order.Order{
		Lines: []order.Line{
			{Item: "pizza", Size: "medium", Quantity: 2, Toppings: []string{"pepperoni", "bacon"}},
			{Item: "pizza", Size: "large", Quantity: 1, Toppings: []string{}},
		},
		PromoCodes: []string{"ILOVEPIZZA"},
		Tip:        order.Tip{Mode: order.TipPercent, Value: 15},
	}
}

// placed saves the example order under a fresh key.
func placed(t *testing.T, s *Store) Stored {
	t.Helper()
	o, p := priced(t, example())
	st, created, err := s.Create(ctx, order.NewID(), "hash", o, p)
	if err != nil || !created {
		t.Fatalf("created is %v, err is %v", created, err)
	}
	return st
}

func TestCreateAndGet_L6(t *testing.T) {
	s, _ := open(t)
	o, p := priced(t, example())
	st, created, err := s.Create(ctx, "key-1", "hash-1", o, p)
	if err != nil || !created {
		t.Fatalf("created is %v, err is %v", created, err)
	}
	if st.Status != order.NotStarted || st.Key != "key-1" || len(st.ID) != 36 {
		t.Errorf("stored = %+v", st)
	}
	// What comes back is what went in, amounts and all.
	if !reflect.DeepEqual(st.Order, o) {
		t.Errorf("the order came back as %+v, want %+v", st.Order, o)
	}
	if !reflect.DeepEqual(st.Price, p) {
		t.Errorf("the price came back as\n%+v\nwant\n%+v", st.Price, p)
	}
	if len(st.History) != 1 || st.History[0].Status != order.NotStarted || st.History[0].At.IsZero() {
		t.Errorf("history = %+v", st.History)
	}
	again, err := s.Get(ctx, st.ID)
	if err != nil || !reflect.DeepEqual(again, st) {
		t.Errorf("Get returned %+v, %v", again, err)
	}
	if _, err := s.Get(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a made-up ID gave %v", err)
	}
}

// The same key any number of times is one order, and always the same one.
func TestSameKeyIsOneOrder_R1_R3(t *testing.T) {
	s, _ := open(t)
	o, p := priced(t, example())
	first, created, err := s.Create(ctx, "key-1", "hash-1", o, p)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	for i := 0; i < 5; i++ {
		again, created, err := s.Create(ctx, "key-1", "hash-1", o, p)
		if err != nil || created || again.ID != first.ID {
			t.Fatalf("retry %d: created is %v, ID is %s, err is %v", i+1, created, again.ID, err)
		}
	}
	// A retry still returns it after the kitchen has moved it on.
	if _, _, err := s.Move(ctx, first.ID, order.Started); err != nil {
		t.Fatal(err)
	}
	again, created, err := s.Create(ctx, "key-1", "hash-1", o, p)
	if err != nil || created || again.ID != first.ID || again.Status != order.Started {
		t.Errorf("after a start: %+v, %v, %v", again.Status, created, err)
	}
	if all, _ := s.List(ctx); len(all) != 1 {
		t.Errorf("%d orders, want 1", len(all))
	}
	byKey, err := s.ByKey(ctx, "key-1")
	if err != nil || byKey.ID != first.ID {
		t.Errorf("ByKey gave %s, %v", byKey.ID, err)
	}
	if _, err := s.ByKey(ctx, "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a key that isn't there gave %v", err)
	}
	// The same key with a different order is refused, and nothing is saved.
	if _, _, err := s.Create(ctx, "key-1", "hash-2", o, p); !errors.Is(err, ErrKeyReused) {
		t.Errorf("a different order under the same key gave %v", err)
	}
}

// Many sends with one key at the same moment still make one order.
func TestSameKeyAtTheSameMoment_R2(t *testing.T) {
	s, _ := open(t)
	o, p := priced(t, example())
	const senders = 20
	ids := make([]string, senders)
	made := make([]bool, senders)
	var wg sync.WaitGroup
	for i := 0; i < senders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st, created, err := s.Create(ctx, "one-key", "hash", o, p)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i], made[i] = st.ID, created
		}(i)
	}
	wg.Wait()
	creates := 0
	for i := range ids {
		if ids[i] != ids[0] {
			t.Errorf("sender %d got %s and sender 1 got %s", i+1, ids[i], ids[0])
		}
		if made[i] {
			creates++
		}
	}
	if all, _ := s.List(ctx); creates != 1 || len(all) != 1 {
		t.Errorf("%d sends made an order and %d orders are stored, want 1 and 1", creates, len(all))
	}
}

func TestUpdate_L3_L5(t *testing.T) {
	s, _ := open(t)
	st := placed(t, s)
	o, p := priced(t, order.Order{Lines: []order.Line{{Item: "pizza", Size: "small", Quantity: 1, Toppings: []string{"garlic"}}}})
	got, err := s.Update(ctx, st.ID, "hash-2", o, p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Order, o) || got.Price.TotalCents != p.TotalCents || len(got.Price.Promos) != 0 {
		t.Errorf("after the update: %+v", got)
	}
	if _, err := s.Update(ctx, "nope", "h", o, p); !errors.Is(err, ErrNotFound) {
		t.Errorf("updating a made-up order gave %v", err)
	}
	// Once the kitchen has started it, it can't be changed.
	if _, _, err := s.Move(ctx, st.ID, order.Started); err != nil {
		t.Fatal(err)
	}
	var wrong *StatusError
	if _, err := s.Update(ctx, st.ID, "hash-3", o, p); !errors.As(err, &wrong) || wrong.Current != order.Started || wrong.Wanted != "" {
		t.Errorf("updating a Started order gave %v", err)
	} else if wrong.Error() != "the order is Started, so it can't be changed" {
		t.Errorf("the error reads %q", wrong.Error())
	}
}

// Every pair of statuses, against the real database. An allowed move
// works. Any other is refused and leaves the order where it was.
func TestEveryMove_L2_L3_L4(t *testing.T) {
	s, _ := open(t)
	// The moves that get an order to each status.
	path := map[order.Status][]order.Status{
		order.NotStarted:     nil,
		order.Started:        {order.Started},
		order.ReadyForPickup: {order.Started, order.ReadyForPickup},
		order.Delivered:      {order.Started, order.ReadyForPickup, order.Delivered},
		order.Cancelled:      {order.Cancelled},
	}
	for _, from := range order.Statuses {
		for _, to := range order.Statuses {
			st := placed(t, s)
			for _, step := range path[from] {
				if _, moved, err := s.Move(ctx, st.ID, step); err != nil || !moved {
					t.Fatalf("getting to %s: moved is %v, err is %v", from, moved, err)
				}
			}
			got, moved, err := s.Move(ctx, st.ID, to)
			switch {
			case order.CanMove(from, to):
				if err != nil || !moved || got.Status != to {
					t.Errorf("%s to %s: status %s, moved %v, err %v", from, to, got.Status, moved, err)
				}
			case from == to:
				// Repeating a move succeeds and changes nothing.
				if err != nil || moved || got.Status != from {
					t.Errorf("%s again: status %s, moved %v, err %v", from, got.Status, moved, err)
				}
			default:
				var wrong *StatusError
				if !errors.As(err, &wrong) || wrong.Current != from || wrong.Wanted != to {
					t.Errorf("%s to %s gave %v", from, to, err)
				}
				if now, _ := s.Get(ctx, st.ID); now.Status != from {
					t.Errorf("%s to %s was refused but the order is now %s", from, to, now.Status)
				}
			}
		}
	}
	if _, _, err := s.Move(ctx, "nope", order.Started); !errors.Is(err, ErrNotFound) {
		t.Errorf("moving a made-up order gave %v", err)
	}
	err := &StatusError{Current: order.Delivered, Wanted: order.Cancelled}
	if err.Error() != "the order is Delivered, so it can't move to Cancelled" {
		t.Errorf("the error reads %q", err.Error())
	}
}

// Doing the same move twice is safe. The second one changes nothing.
func TestRepeatingAMove_R5(t *testing.T) {
	s, _ := open(t)
	for _, to := range []order.Status{order.Started, order.Cancelled} {
		st := placed(t, s)
		first, moved, err := s.Move(ctx, st.ID, to)
		if err != nil || !moved {
			t.Fatal(moved, err)
		}
		for i := 0; i < 3; i++ {
			again, moved, err := s.Move(ctx, st.ID, to)
			if err != nil || moved {
				t.Fatalf("%s again: moved is %v, err is %v", to, moved, err)
			}
			if !reflect.DeepEqual(again, first) {
				t.Errorf("%s again changed the order:\n%+v\n%+v", to, first, again)
			}
		}
	}
}

// A customer's cancel and a kitchen's start arrive together, many times
// over. Exactly one wins every time, and the other is told the real status.
func TestCancelAgainstStart_L8(t *testing.T) {
	s, _ := open(t)
	wins := map[order.Status]int{}
	for i := 0; i < 200; i++ {
		st := placed(t, s)
		moves := []order.Status{order.Cancelled, order.Started}
		moved := make([]bool, 2)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		begin := make(chan struct{})
		for j := range moves {
			wg.Add(1)
			go func(j int) {
				defer wg.Done()
				<-begin
				_, moved[j], errs[j] = s.Move(ctx, st.ID, moves[j])
			}(j)
		}
		close(begin)
		wg.Wait()

		if moved[0] == moved[1] {
			t.Fatalf("round %d: cancel won is %v and start won is %v", i, moved[0], moved[1])
		}
		winner, loser := 0, 1
		if moved[1] {
			winner, loser = 1, 0
		}
		var wrong *StatusError
		if errs[winner] != nil || !errors.As(errs[loser], &wrong) || wrong.Current != moves[winner] {
			t.Fatalf("round %d: the winner got %v and the loser got %v", i, errs[winner], errs[loser])
		}
		if now, _ := s.Get(ctx, st.ID); now.Status != moves[winner] {
			t.Fatalf("round %d: the order is %s and the winner was %s", i, now.Status, moves[winner])
		}
		wins[moves[winner]]++
	}
	t.Logf("cancel won %d times and start won %d", wins[order.Cancelled], wins[order.Started])
}

// The same race with an update in place of the cancel.
func TestUpdateAgainstStart_L8(t *testing.T) {
	s, _ := open(t)
	o, p := priced(t, order.Order{Lines: []order.Line{{Item: "pizza", Size: "small", Quantity: 3, Toppings: []string{}}}})
	for i := 0; i < 200; i++ {
		st := placed(t, s)
		var updateErr, startErr error
		var wg sync.WaitGroup
		begin := make(chan struct{})
		wg.Add(2)
		go func() { defer wg.Done(); <-begin; _, updateErr = s.Update(ctx, st.ID, "new", o, p) }()
		go func() { defer wg.Done(); <-begin; _, _, startErr = s.Move(ctx, st.ID, order.Started) }()
		close(begin)
		wg.Wait()

		// The start always works, since an update leaves the order Not Started.
		if startErr != nil {
			t.Fatalf("round %d: the start gave %v", i, startErr)
		}
		now, _ := s.Get(ctx, st.ID)
		var wrong *StatusError
		switch {
		case updateErr == nil:
			// The update got in first, so the kitchen started the new order.
			if now.Price.TotalCents != p.TotalCents {
				t.Fatalf("round %d: the update won but the total is %d", i, now.Price.TotalCents)
			}
		case errors.As(updateErr, &wrong) && wrong.Current == order.Started:
			// The start got in first, so the order is as the customer sent it.
			if now.Price.TotalCents != st.Price.TotalCents {
				t.Fatalf("round %d: the update lost but the total changed to %d", i, now.Price.TotalCents)
			}
		default:
			t.Fatalf("round %d: the update gave %v", i, updateErr)
		}
	}
}

// Orders are still there when the database is closed and opened again.
func TestOrdersSurviveAReopen(t *testing.T) {
	s, path := open(t)
	st := placed(t, s)
	if _, _, err := s.Move(ctx, st.ID, order.Started); err != nil {
		t.Fatal(err)
	}
	want, _ := s.Get(ctx, st.ID)
	s.Close()

	again, err := Open(path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	got, err := again.Get(ctx, st.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("after reopening: %+v, %v", got, err)
	}
}

func TestListIsOldestFirst(t *testing.T) {
	s, _ := open(t)
	var want []string
	for i := 0; i < 4; i++ {
		want = append(want, placed(t, s).ID)
	}
	all, err := s.List(ctx)
	if err != nil || len(all) != 4 {
		t.Fatal(len(all), err)
	}
	for i, st := range all {
		if st.ID != want[i] {
			t.Errorf("order %d is %s, want %s", i+1, st.ID, want[i])
		}
	}
}

func TestOpenRefusesABadPath(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "no", "such", "folder", "slices.db"), time.Now); err == nil {
		t.Error("a database opened in a folder that isn't there")
	}
}

// A closed database gives an error from every call, and never a half answer.
func TestAClosedDatabaseGivesErrors(t *testing.T) {
	s, _ := open(t)
	st := placed(t, s)
	o, p := priced(t, example())
	s.Close()
	if _, _, err := s.Create(ctx, "k", "h", o, p); err == nil {
		t.Error("Create worked")
	}
	if _, err := s.Update(ctx, st.ID, "h", o, p); err == nil {
		t.Error("Update worked")
	}
	if _, _, err := s.Move(ctx, st.ID, order.Started); err == nil {
		t.Error("Move worked")
	}
	if _, err := s.Get(ctx, st.ID); err == nil {
		t.Error("Get worked")
	}
	if _, err := s.List(ctx); err == nil {
		t.Error("List worked")
	}
	if _, err := s.ByKey(ctx, st.Key); err == nil {
		t.Error("ByKey worked")
	}
}

// A read that lands in the middle of an update sees the order before it or
// after it, never some of each.
func TestAReadSeesOneMoment_L5(t *testing.T) {
	s, _ := open(t)
	st := placed(t, s)
	small, smallPrice := priced(t, example())
	big, bigPrice := priced(t, order.Order{Lines: []order.Line{
		{Item: "pizza", Size: "small", Quantity: 1, Toppings: []string{}},
		{Item: "pizza", Size: "small", Quantity: 1, Toppings: []string{}},
		{Item: "pizza", Size: "large", Quantity: 1, Toppings: []string{"garlic", "onions"}},
	}})

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		for i := 0; i < 300; i++ {
			o, p := small, smallPrice
			if i%2 == 0 {
				o, p = big, bigPrice
			}
			if _, err := s.Update(ctx, st.ID, "hash", o, p); err != nil {
				t.Errorf("update %d: %v", i, err)
				return
			}
		}
	}()
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("a read in the middle of an update panicked: %v", p)
				}
			}()
			for {
				select {
				case <-done:
					return
				default:
				}
				got, err := s.Get(ctx, st.ID)
				if err != nil {
					t.Errorf("read: %v", err)
					return
				}
				if !reflect.DeepEqual(got.Price, smallPrice) && !reflect.DeepEqual(got.Price, bigPrice) {
					t.Errorf("a read saw part of two orders: %d lines, total %d", len(got.Price.Lines), got.Price.TotalCents)
					return
				}
			}
		}()
	}
	wg.Wait()
}
