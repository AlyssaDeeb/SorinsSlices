package builder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/AlyssaDeeb/SorinsSlices/internal/api"
	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/money"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
)

// The kitchen's words for each move it can make.
var kitchenMoves = map[string]order.Status{
	"start":     order.Started,
	"ready":     order.ReadyForPickup,
	"delivered": order.Delivered,
}

// KitchenHelp is how the restaurant's side is used.
const KitchenHelp = `The restaurant's side
  list              every order that's been sent in, with its ID
  start <id>        the kitchen has started it
  ready <id>        it's ready for pickup
  delivered <id>    it's been delivered
The ID is the one list prints.
`

// Kitchen carries out one of the restaurant's commands. list prints every
// order with its ID, and the other three move an order forward by that ID.
func Kitchen(ctx context.Context, c *Client, args []string) (string, error) {
	if len(args) == 0 {
		return KitchenHelp, nil
	}
	if args[0] == "list" && len(args) == 1 {
		orders, err := c.List(ctx)
		if err != nil {
			return "", explain(err)
		}
		if len(orders) == 0 {
			return "No orders have been sent in yet.\n", nil
		}
		var out strings.Builder
		for _, o := range orders {
			fmt.Fprintf(&out, "%s  %-16s  %9s\n", o.ID, o.Status.Label(), money.Format(o.Price.TotalCents))
			for _, l := range o.Price.Lines {
				names := make([]string, len(l.Toppings))
				for i, t := range l.Toppings {
					names[i] = t.Name
				}
				if len(names) == 0 {
					names = []string{"no toppings"}
				}
				fmt.Fprintf(&out, "    %d x %s: %s\n", l.Quantity, l.Name, strings.Join(names, ", "))
			}
		}
		return out.String(), nil
	}
	to, ok := kitchenMoves[args[0]]
	if !ok || len(args) != 2 {
		return "", errors.New("That isn't one of the restaurant's commands.\n" + KitchenHelp)
	}
	res, err := c.Advance(ctx, args[1], to)
	if err != nil {
		return "", explain(err)
	}
	return fmt.Sprintf("Order %s is %s.\n", res.ID, res.Status.Label()), nil
}

// explain turns a failed call into words for the person at the terminal.
func explain(err error) error {
	var e *api.Error
	if !errors.As(err, &e) {
		return fmt.Errorf("No answer came back from the order service. Is it running? (%w)", err)
	}
	return errors.New(strings.Join(append([]string{e.Message}, e.Details...), "\n  "))
}

func marshal(m menu.Menu) ([]byte, error) { return json.Marshal(m) }
