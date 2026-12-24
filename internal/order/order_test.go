package order

import (
	"strings"
	"testing"
)

// Every pair of statuses is checked, so a move that shouldn't work can't
// slip in. The allowed ones are written out here a second time on purpose.
func TestEveryPairOfStatuses_L2_L3_L4(t *testing.T) {
	allowed := map[[2]Status]bool{
		{NotStarted, Started}:       true,
		{Started, ReadyForPickup}:   true,
		{ReadyForPickup, Delivered}: true,
		{NotStarted, Cancelled}:     true,
	}
	for _, from := range Statuses {
		for _, to := range Statuses {
			if got, want := CanMove(from, to), allowed[[2]Status{from, to}]; got != want {
				t.Errorf("%s to %s: allowed is %v, want %v", from.Label(), to.Label(), got, want)
			}
		}
	}
}

func TestFinalStatusesNeverMove_L4(t *testing.T) {
	for _, s := range []Status{Delivered, Cancelled} {
		if next := Next(s); len(next) != 0 {
			t.Errorf("%s can move to %v", s.Label(), next)
		}
		if !strings.Contains(Allowed(s), "final") {
			t.Errorf("Allowed(%s) = %q", s, Allowed(s))
		}
	}
}

func TestOnlyNotStartedIsEditable_L3(t *testing.T) {
	for _, s := range Statuses {
		if got, want := s.Editable(), s == NotStarted; got != want {
			t.Errorf("%s editable is %v", s.Label(), got)
		}
	}
}

func TestOnlyTheCustomerCancels_L3(t *testing.T) {
	for _, m := range Moves {
		if (m.To == Cancelled) != (m.By == Customer) {
			t.Errorf("%s to %s is made by the %s", m.From, m.To, m.By)
		}
	}
	if got := Before(Cancelled); len(got) != 1 || got[0] != NotStarted {
		t.Errorf("Cancelled can be reached from %v", got)
	}
}

func TestAllowedNamesTheMoves_L2(t *testing.T) {
	cases := map[Status]string{
		NotStarted:     "A Not Started order can only move to Started or Cancelled.",
		Started:        "A Started order can only move to Ready for Pickup.",
		ReadyForPickup: "A Ready for Pickup order can only move to Delivered.",
	}
	for s, want := range cases {
		if got := Allowed(s); got != want {
			t.Errorf("Allowed(%s) = %q, want %q", s, got, want)
		}
	}
}

func TestLabelsAndValid_L1(t *testing.T) {
	want := []string{"Not Started", "Started", "Ready for Pickup", "Delivered", "Cancelled"}
	for i, s := range Statuses {
		if s.Label() != want[i] || !s.Valid() {
			t.Errorf("%s reads %q", s, s.Label())
		}
	}
	odd := Status("burnt")
	if odd.Valid() || odd.Label() != "burnt" {
		t.Error("a made-up status passed")
	}
}

func TestCloneIsSeparate(t *testing.T) {
	o := Order{Lines: []Line{{Item: "pizza", Size: "small", Quantity: 1, Toppings: []string{"bacon"}}}, PromoCodes: []string{"SAVE5"}}
	c := o.Clone()
	c.Lines[0].Toppings[0] = "garlic"
	c.Lines[0].Quantity = 9
	c.PromoCodes[0] = "OTHER"
	if o.Lines[0].Toppings[0] != "bacon" || o.Lines[0].Quantity != 1 || o.PromoCodes[0] != "SAVE5" {
		t.Errorf("changing the copy changed the original: %+v", o)
	}
}

func TestNewID_A5(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := NewID()
		if len(id) != 36 || id[14] != '4' || strings.Count(id, "-") != 4 || !strings.ContainsRune("89ab", rune(id[19])) {
			t.Fatalf("%q isn't a version 4 UUID", id)
		}
		if seen[id] {
			t.Fatalf("%q came up twice", id)
		}
		seen[id] = true
	}
}
