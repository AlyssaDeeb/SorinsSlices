// Package builder is the customer's side: the order being built, the
// commands that change it, the running total, the receipt and the sending.
//
// It prices with the same function the service uses, from the menu the
// service sent, so the total it shows is the total that's charged (P9).
// Every command saves the draft, and the draft holds the retry key, so a
// send that times out can always be tried again safely (R4).
//
// It deliberately keeps no prices of its own. It can't start an order
// without the service, because the menu comes from there (M2).
package builder

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/AlyssaDeeb/SorinsSlices/internal/api"
	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/money"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/pricing"
)

// Builder is one customer's order builder.
type Builder struct {
	client *Client
	path   string
	draft  Draft
	menu   menu.Menu
}

// Open picks up the saved draft at path, or starts a new order if there
// isn't one. It returns what to show the customer first.
func Open(ctx context.Context, client *Client, path string) (*Builder, string, error) {
	b := &Builder{client: client, path: path}
	d, m, found, err := load(path)
	if err != nil {
		return nil, "", err
	}
	if !found {
		if err := b.startNew(ctx); err != nil {
			return nil, "", err
		}
		return b, "A new order. Type help to see what you can do.\n", nil
	}
	b.draft, b.menu = d, m
	switch d.State {
	case Sending:
		return b, "Your last order was sent and no answer came back. Type send to try again. It can't make a second order.\n", nil
	case Placed:
		return b, fmt.Sprintf("Your order %s is with the restaurant. Type status to check on it, or new to start another.\n", d.OrderID), nil
	}
	return b, "Picking up your saved order.\n" + b.summary(), nil
}

// Draft returns the draft as it is now.
func (b *Builder) Draft() Draft { return b.draft }

// Price is the order's price as the customer sees it.
func (b *Builder) Price() pricing.Price { return pricing.Calculate(b.menu, b.draft.Order) }

// startNew fetches the menu and begins an empty order with a new retry key.
func (b *Builder) startNew(ctx context.Context) error {
	raw, m, err := b.fetchMenu(ctx)
	if err != nil {
		return err
	}
	b.menu = m
	b.draft = Draft{State: Building, Key: order.NewID(), Menu: raw, Order: order.Order{Lines: []order.Line{}}}
	return save(b.path, b.draft)
}

func (b *Builder) fetchMenu(ctx context.Context) ([]byte, menu.Menu, error) {
	m, err := b.client.Menu(ctx)
	if err != nil {
		return nil, m, fmt.Errorf("The menu couldn't be fetched from %s. Is the order service running? (%w)", b.client.BaseURL, err)
	}
	raw, err := marshal(m)
	return raw, m, err
}

const help = `Building your order
  menu                              what's on the menu
  add <size> [toppings]             add a pizza:  add large pepperoni, extra cheese
  remove <line>                     take a line off
  size <line> <size>                change a line's size
  qty <line> <number>               change how many
  topping add <line> <toppings>     put toppings on a line
  topping remove <line> <toppings>  take toppings off a line
  tip <amount>  or  tip <number>%   set the tip:  tip 3.50  or  tip 15%
  tip none                          take the tip off
  promo <code>                      add a promo code
  promo remove                      take the promo code off
  print                             print the order like a receipt
Sending it
  send                              send the order, or the changes to it
  status                            check on the order
  cancel                            cancel it, before the kitchen starts
  new                               start another order
  quit                              leave. Your order is saved.
`

// Run carries out one typed command and returns what to show. It never
// fails: anything that goes wrong is said in the text.
func (b *Builder) Run(ctx context.Context, typed string) string {
	words := strings.Fields(strings.ToLower(typed))
	if len(words) == 0 {
		return ""
	}
	cmd, args := words[0], words[1:]
	var out string
	var err error
	switch cmd {
	case "help", "?":
		return help
	case "menu":
		return b.showMenu()
	case "print", "describe", "show", "receipt":
		return Receipt(b.menu, b.draft.Order, b.Price()) + b.notices()
	case "add":
		out, err = b.change(func(o *order.Order) error { return b.add(o, args) })
	case "remove":
		out, err = b.change(func(o *order.Order) error {
			i, _, err := lineOf(*o, args, 0, "remove <line>")
			if err != nil {
				return err
			}
			o.Lines = append(o.Lines[:i], o.Lines[i+1:]...)
			return nil
		})
	case "size":
		out, err = b.change(func(o *order.Order) error {
			i, rest, err := lineOf(*o, args, 1, "size <line> <size>")
			if err != nil {
				return err
			}
			o.Lines[i].Size = rest[0]
			return nil
		})
	case "qty", "quantity":
		out, err = b.change(func(o *order.Order) error {
			i, rest, err := lineOf(*o, args, 1, "qty <line> <number>")
			if err != nil {
				return err
			}
			n, err := strconv.ParseInt(rest[0], 10, 64)
			if err != nil {
				return fmt.Errorf("%q isn't a whole number.", rest[0])
			}
			o.Lines[i].Quantity = n
			return nil
		})
	case "topping", "toppings":
		out, err = b.change(func(o *order.Order) error { return b.topping(o, args) })
	case "tip":
		out, err = b.tip(args)
	case "promo":
		out, err = b.promo(args)
	case "send":
		return b.send(ctx)
	case "status":
		return b.status(ctx)
	case "cancel":
		return b.cancel(ctx)
	case "new":
		if b.draft.State == Sending {
			return "Your last order was sent and no answer came back. Type send first, to find out if the restaurant has it.\n"
		}
		if err := b.startNew(ctx); err != nil {
			return sentence(err)
		}
		return "A new order.\n"
	default:
		return fmt.Sprintf("%q isn't something this can do. Type help to see what is.\n", cmd)
	}
	if err != nil {
		// A command that can't be done changes nothing (O6).
		return sentence(err)
	}
	return out
}

// change makes one change to the order. The change is tried on a copy. If
// it can't be done, or leaves the order with a problem, the order is left
// exactly as it was (O6).
func (b *Builder) change(edit func(o *order.Order) error) (string, error) {
	return b.changeTip(edit, false)
}

func (b *Builder) changeTip(edit func(o *order.Order) error, settingTip bool) (string, error) {
	switch {
	case b.draft.State == Sending:
		return "", errors.New("Your order was sent and no answer came back, so it can't be changed yet. Type send to try again.")
	case b.draft.State == Placed && b.draft.Status != "" && !b.draft.Status.Editable():
		return "", fmt.Errorf("Your order is %s, so it can no longer be changed. Type new to start another.", b.draft.Status.Label())
	}
	before := b.Price()
	next := b.draft.Order.Clone()
	if err := edit(&next); err != nil {
		return "", err
	}
	after := pricing.Calculate(b.menu, next)

	// When the order drops under a dollar tip, the tip is lowered to the
	// same share of the new bill, and the customer is told (T5).
	var note string
	if !settingTip && next.Tip.Mode == order.TipDollars && next.Tip.Value > after.BillCents {
		old := next.Tip.Value
		next.Tip.Value = 0
		if before.BillCents > 0 {
			next.Tip.Value = money.Share(old, after.BillCents, before.BillCents)
		}
		after = pricing.Calculate(b.menu, next)
		note = fmt.Sprintf("Your tip was %s, which is more than this order now comes to. It's been lowered to %s, the same share of the bill. Type tip to change it.\n",
			money.Format(old), money.Format(next.Tip.Value))
	}
	if problems := after.Blocking(); len(problems) > 0 {
		msgs := make([]string, len(problems))
		for i, p := range problems {
			msgs[i] = p.Message
		}
		return "", errors.New(strings.Join(msgs, "\n"))
	}
	// Saved first. If the save fails, the order stays as it was.
	changed := b.draft
	changed.Order = next
	changed.Unsent = b.draft.State == Placed
	if err := save(b.path, changed); err != nil {
		return "", err
	}
	b.draft = changed
	return note + b.summary(), nil
}

// summary is what's shown after every change: the running total, and
// anything the customer should know about the order.
func (b *Builder) summary() string {
	p := b.Price()
	out := b.notices()
	out += fmt.Sprintf("Total %s\n", money.Format(p.TotalCents))
	if b.draft.State == Placed && b.draft.Unsent {
		out += "The restaurant doesn't have these changes yet. Type send.\n"
	}
	return out
}

// notices says which promo codes are on the order but not taking anything
// off, and why (D4).
func (b *Builder) notices() string {
	var out string
	for _, pr := range b.Price().Promos {
		if !pr.Applied {
			out += fmt.Sprintf("%s is on your order but isn't taking anything off yet. It %s.\n", pr.Code, pr.Reason)
		}
	}
	return out
}

// add adds a line. "add large pepperoni" is a pizza, since large is a size
// of pizza. An item with no sizes is added by its own name.
func (b *Builder) add(o *order.Order, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("Add what? Type it like: add large pepperoni")
	}
	line := order.Line{Quantity: 1, Toppings: []string{}}
	rest := args[1:]
	if item, ok := b.menu.Item(args[0]); ok {
		line.Item = item.ID
		if len(item.Sizes) > 0 {
			if len(rest) == 0 {
				return fmt.Errorf("What size of %s? The sizes are %s.", item.Name, sizesOf(item))
			}
			line.Size, rest = rest[0], rest[1:]
		}
	} else {
		var owners []menu.Item
		for _, it := range b.menu.Items {
			if _, ok := it.Size(args[0]); ok {
				owners = append(owners, it)
			}
		}
		if len(owners) != 1 {
			return fmt.Errorf("%q isn't a size or something on the menu. Type menu to see what is.", args[0])
		}
		line.Item, line.Size = owners[0].ID, args[0]
	}
	ids, err := b.toppings(rest)
	if err != nil {
		return err
	}
	line.Toppings = ids
	o.Lines = append(o.Lines, line)
	return nil
}

func (b *Builder) topping(o *order.Order, args []string) error {
	const usage = "topping add <line> <toppings>, or topping remove <line> <toppings>"
	if len(args) < 3 || (args[0] != "add" && args[0] != "remove") {
		return fmt.Errorf("Type it like: %s", usage)
	}
	i, rest, err := lineOf(*o, args[1:], 1, usage)
	if err != nil {
		return err
	}
	ids, err := b.toppings(rest)
	if err != nil {
		return err
	}
	line := &o.Lines[i]
	for _, id := range ids {
		at := -1
		for j, have := range line.Toppings {
			if have == id {
				at = j
			}
		}
		t, _, _ := b.menu.Topping(id)
		switch {
		case args[0] == "add" && at >= 0:
			return fmt.Errorf("Line %d already has %s. A topping goes on once.", i+1, t.Name)
		case args[0] == "add":
			line.Toppings = append(line.Toppings, id)
		case at < 0:
			return fmt.Errorf("Line %d doesn't have %s.", i+1, t.Name)
		default:
			line.Toppings = append(line.Toppings[:at], line.Toppings[at+1:]...)
		}
	}
	return nil
}

// toppings reads typed toppings into ids. They can be split by commas or
// by spaces, and a topping with two words in its name can be typed with a
// space: "extra cheese, bacon" and "extra cheese bacon" both work.
func (b *Builder) toppings(words []string) ([]string, error) {
	words = strings.Fields(strings.ReplaceAll(strings.Join(words, " "), ",", " "))
	ids := []string{}
	for i := 0; i < len(words); {
		found := false
		for n := min(4, len(words)-i); n > 0 && !found; n-- {
			id := strings.Join(words[i:i+n], "-")
			if _, _, ok := b.menu.Topping(id); ok {
				ids, i, found = append(ids, id), i+n, true
			}
		}
		if !found {
			names := make([]string, len(b.menu.Toppings))
			for j, t := range b.menu.Toppings {
				names[j] = t.Name
			}
			return nil, fmt.Errorf("%q isn't a topping. The toppings are %s.", words[i], strings.Join(names, ", "))
		}
	}
	return ids, nil
}

// tip sets the tip: "tip 3.50" is dollars, "tip 15%" is a percentage of
// the bill, and "tip none" takes it off (T1).
func (b *Builder) tip(args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New("Type it like: tip 3.50, or tip 15%, or tip none")
	}
	var tip order.Tip
	switch typed := args[0]; {
	case typed == "none":
	case strings.HasSuffix(typed, "%"):
		n, err := strconv.ParseInt(strings.TrimSuffix(typed, "%"), 10, 64)
		if err != nil {
			return "", fmt.Errorf("%q isn't a percentage. A percent tip is a whole number, like 15%%. For an exact amount, type dollars, like tip 3.50.", typed)
		}
		tip = order.Tip{Mode: order.TipPercent, Value: n}
	default:
		cents, err := money.Parse(typed)
		if err != nil {
			return "", err
		}
		tip = order.Tip{Mode: order.TipDollars, Value: cents}
	}
	return b.changeTip(func(o *order.Order) error { o.Tip = tip; return nil }, true)
}

// promo adds a code, or takes one off. A code that conflicts with one
// that's on is refused, and the one that's on stays (D3).
func (b *Builder) promo(args []string) (string, error) {
	if len(args) == 0 || len(args) > 2 {
		return "", errors.New("Type it like: promo SAVE5, or promo remove")
	}
	if args[0] == "remove" {
		return b.change(func(o *order.Order) error {
			if len(o.PromoCodes) == 0 {
				return errors.New("There's no promo code on your order.")
			}
			if len(args) == 1 {
				o.PromoCodes = nil
				return nil
			}
			for i, code := range o.PromoCodes {
				if code == menu.Code(args[1]) {
					o.PromoCodes = append(o.PromoCodes[:i], o.PromoCodes[i+1:]...)
					return nil
				}
			}
			return fmt.Errorf("%s isn't on your order.", menu.Code(args[1]))
		})
	}
	if len(args) != 1 {
		return "", errors.New("Type it like: promo SAVE5, or promo remove")
	}
	code := menu.Code(args[0])
	return b.change(func(o *order.Order) error {
		if _, ok := b.menu.Promo(code); !ok {
			return fmt.Errorf("%s isn't a promo code.", code)
		}
		for _, on := range o.PromoCodes {
			if on == code {
				return fmt.Errorf("%s is already on your order.", code)
			}
			if b.menu.Conflict(code, on) {
				return fmt.Errorf("%s can't be used with %s, which is on your order. %s stays. To switch, type promo remove and then promo %s.", code, on, on, code)
			}
		}
		o.PromoCodes = append(o.PromoCodes, code)
		return nil
	})
}

// send sends the order. The draft is marked as sending and saved before
// anything goes out, so the key survives whatever happens next (R4).
func (b *Builder) send(ctx context.Context) string {
	p := b.Price()
	if b.draft.State != Sending && len(p.Problems) > 0 {
		out := "This order can't be sent yet.\n"
		for _, pr := range p.Problems {
			out += "  " + pr.Message + "\n"
		}
		return out
	}
	req := api.OrderRequest{Order: b.draft.Order, ShownTotalCents: &p.TotalCents}

	if b.draft.State == Placed {
		if !b.draft.Unsent {
			return fmt.Sprintf("Your order %s is already with the restaurant, and nothing has changed since.\n", b.draft.OrderID)
		}
		res, err := b.client.Update(ctx, b.draft.OrderID, req)
		if err != nil {
			return b.refused(ctx, err, "Your changes weren't sent. Type send to try again.\n")
		}
		b.draft.Unsent, b.draft.Status = false, res.Status
		b.keep()
		return fmt.Sprintf("Your changes are with the restaurant. The total is %s.\n", money.Format(res.Price.TotalCents))
	}

	b.draft.State = Sending
	if err := save(b.path, b.draft); err != nil {
		b.draft.State = Building
		return sentence(err)
	}
	res, err := b.client.Send(ctx, b.draft.Key, req)
	if err != nil {
		return b.refused(ctx, err, "No answer came back, so it isn't known if the restaurant has your order. It's saved. Type send to try again. It can't make a second order.\n")
	}
	b.draft.State, b.draft.OrderID, b.draft.Status, b.draft.Unsent = Placed, res.ID, res.Status, false
	b.keep()
	return fmt.Sprintf("Sent. Your order ID is %s.\nThe restaurant will charge %s. Status: %s.\n", res.ID, money.Format(res.Price.TotalCents), res.Status.Label())
}

// refused handles a send or an update that didn't work. No answer leaves
// the draft waiting. A refusal from the service puts it back in the
// customer's hands, with the reason.
func (b *Builder) refused(ctx context.Context, err error, noAnswer string) string {
	var e *api.Error
	if !errors.As(err, &e) {
		return noAnswer
	}
	if b.draft.State == Sending {
		b.draft.State = Building
	}
	out := e.Message + "\n"
	for _, d := range e.Details {
		out += "  " + d + "\n"
	}
	switch e.Code {
	case api.CodeTotalMismatch:
		// The restaurant's menu isn't the one this order was priced
		// with. Fetch it again and show the new total (P10).
		if raw, m, err := b.fetchMenu(ctx); err == nil {
			b.draft.Menu, b.menu = raw, m
			if b.draft.State == Placed {
				out = "The restaurant's menu has changed since you started. Your changes weren't sent.\n" + b.summary()
			} else {
				out = "The restaurant's menu has changed since you started. Nothing was ordered.\n" + b.summary() + "Type send to order at this total.\n"
			}
		}
	case api.CodeNotAllowed:
		// The order can't be changed any more. A change that was waiting
		// to be sent is dropped, so the builder shows what the
		// restaurant has (L3).
		if got, err := b.client.Get(ctx, b.draft.OrderID); err == nil {
			b.draft.Status = got.Status
			if b.draft.Unsent {
				b.draft.Order, b.draft.Unsent = got.Order, false
				out += "Your changes weren't made. Your order is back to what the restaurant has.\n"
			}
		}
		out += "Type status to see where it is, or new to start another order.\n"
	}
	b.keep()
	return out
}

func (b *Builder) status(ctx context.Context) string {
	switch b.draft.State {
	case Building:
		return "This order hasn't been sent yet. Type send when it's ready.\n"
	case Sending:
		return "Your order was sent and no answer came back. Type send to try again.\n"
	}
	res, err := b.client.History(ctx, b.draft.OrderID)
	if err != nil {
		return b.refused(ctx, err, "No answer came back. Type status to try again.\n")
	}
	b.draft.Status = res.Status
	b.keep()
	out := fmt.Sprintf("Order %s is %s.\n", res.ID, res.Status.Label())
	for _, c := range res.History {
		out += fmt.Sprintf("  %s  %s\n", c.At.Local().Format("3:04 PM"), c.Status.Label())
	}
	return out
}

func (b *Builder) cancel(ctx context.Context) string {
	switch b.draft.State {
	case Building:
		return "This order hasn't been sent, so there's nothing to cancel. Type new to start over.\n"
	case Sending:
		return "Your order was sent and no answer came back. Type send first, to find out if the restaurant has it.\n"
	}
	res, err := b.client.Cancel(ctx, b.draft.OrderID)
	if err != nil {
		return b.refused(ctx, err, "No answer came back. Type cancel to try again. Cancelling twice is safe.\n")
	}
	b.draft.Status, b.draft.Unsent = res.Status, false
	b.keep()
	return fmt.Sprintf("Order %s is cancelled. You won't be charged. Type new to start another.\n", res.ID)
}

func (b *Builder) showMenu() string {
	var out strings.Builder
	for _, it := range b.menu.Items {
		if len(it.Sizes) == 0 {
			fmt.Fprintf(&out, "%s  %s\n", it.Name, money.Format(it.BaseCents))
		}
		for _, s := range it.Sizes {
			fmt.Fprintf(&out, "%s %s  %s\n", strings.ToLower(s.Name), it.Name, money.Format(s.BaseCents))
		}
	}
	for _, tier := range b.menu.Tiers {
		var names []string
		for _, t := range b.menu.Toppings {
			if t.Tier == tier.ID {
				names = append(names, t.Name)
			}
		}
		fmt.Fprintf(&out, "%s toppings, %s of the base price each: %s\n", tier.Name, menu.Percent(tier.RateBP), strings.Join(names, ", "))
	}
	for _, p := range b.menu.Promos {
		fmt.Fprintf(&out, "Promo code %s: %s\n", p.Code, p.Describe())
	}
	fmt.Fprintf(&out, "Tax is %s.\n", menu.Percent(b.menu.TaxRateBP))
	return out.String()
}

// keep saves the draft after talking to the service. The order itself
// hasn't changed here, so a failed save loses nothing the service doesn't have.
func (b *Builder) keep() { save(b.path, b.draft) }

// lineOf reads a line number, counted from 1, and checks that the right
// number of words follow it.
func lineOf(o order.Order, args []string, more int, usage string) (int, []string, error) {
	if len(args) < 1+more || (more == 0 && len(args) != 1) {
		return 0, nil, fmt.Errorf("Type it like: %s", usage)
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n < 1 || n > len(o.Lines) {
		if len(o.Lines) == 0 {
			return 0, nil, errors.New("There's nothing in the order yet.")
		}
		return 0, nil, fmt.Errorf("%q isn't a line. The order has lines 1 to %d.", args[0], len(o.Lines))
	}
	return n - 1, args[1:], nil
}

func sizesOf(it menu.Item) string {
	ids := make([]string, len(it.Sizes))
	for i, s := range it.Sizes {
		ids[i] = s.ID
	}
	return strings.Join(ids, ", ")
}

// sentence shows an error as a line of its own.
func sentence(err error) string { return err.Error() + "\n" }
