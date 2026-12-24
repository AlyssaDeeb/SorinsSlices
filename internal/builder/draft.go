package builder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
)

// Where a draft is.
const (
	// The customer is still putting the order together.
	Building = "building"
	// The order was sent and no answer has come back. It can't be edited
	// until one does (R4).
	Sending = "sending"
	// The restaurant has the order.
	Placed = "placed"
)

// Draft is the order being built, as it's kept on the customer's
// computer. It's saved after every change, so closing the terminal in the
// middle of anything loses nothing.
type Draft struct {
	State string `json:"state"`
	// The retry key. It's made once, when the order is started, and
	// saved before the first send (R4).
	Key string `json:"key"`
	// Set once the order is placed.
	OrderID string       `json:"order_id,omitempty"`
	Status  order.Status `json:"status,omitempty"`
	// True when a placed order has changes that haven't been sent.
	Unsent bool        `json:"unsent,omitempty"`
	Order  order.Order `json:"order"`
	// The menu the builder fetched, as the service sent it (M2).
	Menu json.RawMessage `json:"menu"`
}

// load reads a draft. A file that isn't there is not an error: ok is false.
func load(path string) (d Draft, m menu.Menu, ok bool, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return d, m, false, nil
	}
	if err != nil {
		return d, m, false, err
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, m, false, fmt.Errorf("The saved order at %s can't be read. (%w)", path, err)
	}
	if m, err = menu.Parse(d.Menu); err != nil {
		return d, m, false, fmt.Errorf("The saved order at %s has a menu that can't be read. (%w)", path, err)
	}
	return d, m, true, nil
}

// save writes the draft to a new file and swaps it in, so a crash in the
// middle of a save can't leave half a file.
func save(path string, d Draft) error {
	wire, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, wire, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
