package order

import "strings"

// Status is where an order is in its life (L1).
type Status string

// The five statuses. The brief names the first four, and Cancelled is where
// a cancelled order goes.
const (
	NotStarted     Status = "not_started"
	Started        Status = "started"
	ReadyForPickup Status = "ready_for_pickup"
	Delivered      Status = "delivered"
	Cancelled      Status = "cancelled"
)

// Statuses lists every status, in the order an order moves through them.
var Statuses = []Status{NotStarted, Started, ReadyForPickup, Delivered, Cancelled}

// Label is the status as a person reads it.
func (s Status) Label() string {
	switch s {
	case NotStarted:
		return "Not Started"
	case Started:
		return "Started"
	case ReadyForPickup:
		return "Ready for Pickup"
	case Delivered:
		return "Delivered"
	case Cancelled:
		return "Cancelled"
	}
	return string(s)
}

// Valid reports whether s is one of the five statuses.
func (s Status) Valid() bool {
	for _, known := range Statuses {
		if s == known {
			return true
		}
	}
	return false
}

// Who can make a move.
const (
	Customer = "customer"
	Kitchen  = "kitchen"
)

// Move is one allowed change of status, and who makes it.
type Move struct {
	From Status
	To   Status
	By   string
	// What happens, for the lifecycle chart in the docs.
	Label string
}

// Moves is every change of status that's allowed. Anything that isn't here
// is refused (L2). Status only goes forward, one step at a time, and only
// the customer cancels, while the order is Not Started (L3).
var Moves = []Move{
	{NotStarted, Started, Kitchen, "kitchen starts it"},
	{Started, ReadyForPickup, Kitchen, "kitchen marks it ready"},
	{ReadyForPickup, Delivered, Kitchen, "kitchen delivers it"},
	{NotStarted, Cancelled, Customer, "customer cancels"},
}

// CanMove reports whether an order can go from one status to another.
func CanMove(from, to Status) bool {
	for _, m := range Moves {
		if m.From == from && m.To == to {
			return true
		}
	}
	return false
}

// Next lists the statuses an order can move to from here. Delivered and
// Cancelled have none, since they're final (L4).
func Next(from Status) []Status {
	var next []Status
	for _, m := range Moves {
		if m.From == from {
			next = append(next, m.To)
		}
	}
	return next
}

// Before lists the statuses an order can be in to move to this one.
func Before(to Status) []Status {
	var before []Status
	for _, m := range Moves {
		if m.To == to {
			before = append(before, m.From)
		}
	}
	return before
}

// Editable reports whether the customer can still update or cancel (L3).
func (s Status) Editable() bool { return s == NotStarted }

// Allowed says, in words, what an order in this status can do next. It's
// the second half of every refusal (L2).
func Allowed(from Status) string {
	next := Next(from)
	if len(next) == 0 {
		return "A " + from.Label() + " order is final. It can't move again."
	}
	labels := make([]string, len(next))
	for i, s := range next {
		labels[i] = s.Label()
	}
	return "A " + from.Label() + " order can only move to " + strings.Join(labels, " or ") + "."
}
