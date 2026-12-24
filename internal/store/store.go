// Package store keeps orders in SQLite: each order, its lines, its retry
// key and every change of status.
//
// Its errors say what happened: not found, the key was used for a different
// order, or the order is in the wrong status. Turning those into HTTP
// answers is the api package's job.
//
// It deliberately has no menu in it. A stored order holds the amounts it
// was charged, so it never needs the menu to be read back (L6).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // The SQLite driver, in pure Go.

	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/pricing"
)

// Schema is every table the store keeps. The data model in the docs is
// drawn from it.
const Schema = `
CREATE TABLE IF NOT EXISTS orders (
	id              TEXT PRIMARY KEY,
	idempotency_key TEXT NOT NULL UNIQUE,
	request_hash    TEXT NOT NULL,
	status          TEXT NOT NULL,
	tip_mode        TEXT NOT NULL,
	tip_value       INTEGER NOT NULL,
	subtotal_cents  INTEGER NOT NULL,
	discount_cents  INTEGER NOT NULL,
	tax_cents       INTEGER NOT NULL,
	bill_cents      INTEGER NOT NULL,
	tip_cents       INTEGER NOT NULL,
	total_cents     INTEGER NOT NULL,
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS order_lines (
	order_id    TEXT NOT NULL REFERENCES orders(id),
	position    INTEGER NOT NULL,
	item_id     TEXT NOT NULL,
	size_id     TEXT NOT NULL,
	name        TEXT NOT NULL,
	quantity    INTEGER NOT NULL,
	base_cents  INTEGER NOT NULL,
	unit_cents  INTEGER NOT NULL,
	total_cents INTEGER NOT NULL,
	PRIMARY KEY (order_id, position)
);
CREATE TABLE IF NOT EXISTS line_toppings (
	order_id   TEXT NOT NULL REFERENCES orders(id),
	position   INTEGER NOT NULL,
	slot       INTEGER NOT NULL,
	topping_id TEXT NOT NULL,
	name       TEXT NOT NULL,
	cents      INTEGER NOT NULL,
	PRIMARY KEY (order_id, position, slot)
);
CREATE TABLE IF NOT EXISTS order_promos (
	order_id       TEXT NOT NULL REFERENCES orders(id),
	slot           INTEGER NOT NULL,
	code           TEXT NOT NULL,
	describe       TEXT NOT NULL,
	applied        INTEGER NOT NULL,
	discount_cents INTEGER NOT NULL,
	reason         TEXT NOT NULL,
	PRIMARY KEY (order_id, slot)
);
CREATE TABLE IF NOT EXISTS status_changes (
	order_id TEXT NOT NULL REFERENCES orders(id),
	seq      INTEGER NOT NULL,
	status   TEXT NOT NULL,
	at       TEXT NOT NULL,
	PRIMARY KEY (order_id, seq)
);`

// ErrNotFound means no order has that ID or key.
var ErrNotFound = errors.New("no such order")

// ErrKeyReused means the retry key was already used for a different order (R3).
var ErrKeyReused = errors.New("the retry key was used for a different order")

// StatusError means the order isn't in a status that allows what was asked.
// Wanted is the status it was being moved to, or empty for an update.
type StatusError struct {
	Current order.Status
	Wanted  order.Status
}

func (e *StatusError) Error() string {
	if e.Wanted == "" {
		return fmt.Sprintf("the order is %s, so it can't be changed", e.Current.Label())
	}
	return fmt.Sprintf("the order is %s, so it can't move to %s", e.Current.Label(), e.Wanted.Label())
}

// Stored is an order as the store keeps it.
type Stored struct {
	ID        string
	Key       string
	Hash      string
	Status    order.Status
	Order     order.Order
	Price     pricing.Price
	History   []Change
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Change is one change of status and when it happened (L7).
type Change struct {
	Status order.Status `json:"status"`
	At     time.Time    `json:"at"`
}

// Store is the open database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens the database at path, making it and its tables if they aren't
// there. The clock is passed in, so a test never reads the wall clock.
func Open(path string, now func() time.Time) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// One connection, so SQLite runs one piece of work at a time. That's
	// what makes "only if it's still Not Started" have one winner (L8).
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(Schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("the database at %s can't be set up: %w", path, err)
	}
	return &Store{db: db, now: now}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Create saves a new order under a retry key. If the key was used before
// for the same order, it returns that order and created is false, so a
// retry never makes a second one (R1). The order and its key are saved in
// one transaction (R2).
func (s *Store) Create(ctx context.Context, key, hash string, o order.Order, p pricing.Price) (st Stored, created bool, err error) {
	var id string
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var oldHash string
		switch err := tx.QueryRowContext(ctx, `SELECT id, request_hash FROM orders WHERE idempotency_key = ?`, key).Scan(&id, &oldHash); {
		case err == nil:
			if oldHash != hash {
				return ErrKeyReused
			}
			st, err = get(ctx, tx, id)
			return err
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		id, created = order.NewID(), true
		at := stamp(s.now())
		if _, err := tx.ExecContext(ctx, `INSERT INTO orders VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, key, hash, order.NotStarted, o.Tip.Mode, o.Tip.Value,
			p.SubtotalCents, p.DiscountCents, p.TaxCents, p.BillCents, p.TipCents, p.TotalCents, at, at); err != nil {
			return err
		}
		if err := writeLines(ctx, tx, id, o, p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO status_changes VALUES (?, 1, ?, ?)`, id, order.NotStarted, at); err != nil {
			return err
		}
		st, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return Stored{}, false, err
	}
	return st, created, nil
}

// Update replaces an order's lines, promo codes, tip and amounts, but only
// while it's still Not Started (L3). The order keeps its ID, key and status (L5).
func (s *Store) Update(ctx context.Context, id, hash string, o order.Order, p pricing.Price) (st Stored, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE orders SET request_hash=?, tip_mode=?, tip_value=?, subtotal_cents=?, discount_cents=?,
			tax_cents=?, bill_cents=?, tip_cents=?, total_cents=?, updated_at=? WHERE id=? AND status=?`,
			hash, o.Tip.Mode, o.Tip.Value, p.SubtotalCents, p.DiscountCents, p.TaxCents, p.BillCents, p.TipCents, p.TotalCents,
			stamp(s.now()), id, order.NotStarted)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return whyNot(ctx, tx, id, "")
		}
		for _, table := range []string{"line_toppings", "order_lines", "order_promos"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE order_id=?`, id); err != nil {
				return err
			}
		}
		if err := writeLines(ctx, tx, id, o, p); err != nil {
			return err
		}
		st, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return Stored{}, err
	}
	return st, nil
}

// Move changes an order's status, but only from a status that allows it.
// The change and its row in the history are one transaction (L7).
//
// Moving to the status the order is already in succeeds and changes
// nothing, and moved is false, so a retry is safe (R5).
func (s *Store) Move(ctx context.Context, id string, to order.Status) (st Stored, moved bool, err error) {
	from := order.Before(to)
	err = s.tx(ctx, func(tx *sql.Tx) error {
		at := stamp(s.now())
		args := []any{to, at, id}
		for _, f := range from {
			args = append(args, f)
		}
		res, err := tx.ExecContext(ctx, `UPDATE orders SET status=?, updated_at=? WHERE id=? AND status IN (`+marks(len(from))+`)`, args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			err := whyNot(ctx, tx, id, to)
			var wrong *StatusError
			if !errors.As(err, &wrong) || wrong.Current != to {
				return err
			}
		} else {
			moved = true
			if _, err := tx.ExecContext(ctx, `INSERT INTO status_changes SELECT ?, COALESCE(MAX(seq), 0) + 1, ?, ? FROM status_changes WHERE order_id=?`, id, to, at, id); err != nil {
				return err
			}
		}
		st, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return Stored{}, false, err
	}
	return st, moved, nil
}

// whyNot explains a write that changed nothing: there's no such order, or
// it's in the wrong status.
func whyNot(ctx context.Context, tx *sql.Tx, id string, wanted order.Status) error {
	var current order.Status
	if err := tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE id=?`, id).Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	return &StatusError{Current: current, Wanted: wanted}
}

// ByKey finds the order a retry key was used for.
func (s *Store) ByKey(ctx context.Context, key string) (st Stored, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var id string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM orders WHERE idempotency_key=?`, key).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		st, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return Stored{}, err
	}
	return st, nil
}

// List returns every order, oldest first.
func (s *Store) List(ctx context.Context) (out []Stored, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var ids []string
		err := each(ctx, tx, `SELECT id FROM orders ORDER BY created_at, rowid`, nil, func(r *sql.Rows) error {
			var id string
			if err := r.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
			return nil
		})
		if err != nil {
			return err
		}
		out = make([]Stored, 0, len(ids))
		for _, id := range ids {
			st, err := get(ctx, tx, id)
			if err != nil {
				return err
			}
			out = append(out, st)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Get reads one order with its lines, promo codes and history.
func (s *Store) Get(ctx context.Context, id string) (st Stored, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		st, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return Stored{}, err
	}
	return st, nil
}

// get reads one order inside a transaction. An order is spread over
// several tables, and the transaction is what makes a read see all of them
// at one moment, never in the middle of an update.
func get(ctx context.Context, tx *sql.Tx, id string) (Stored, error) {
	st := Stored{ID: id}
	var created, updated string
	p := &st.Price
	err := tx.QueryRowContext(ctx, `SELECT idempotency_key, request_hash, status, tip_mode, tip_value, subtotal_cents, discount_cents,
		tax_cents, bill_cents, tip_cents, total_cents, created_at, updated_at FROM orders WHERE id=?`, id).Scan(
		&st.Key, &st.Hash, &st.Status, &st.Order.Tip.Mode, &st.Order.Tip.Value, &p.SubtotalCents, &p.DiscountCents,
		&p.TaxCents, &p.BillCents, &p.TipCents, &p.TotalCents, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Stored{}, ErrNotFound
	}
	if err != nil {
		return Stored{}, err
	}
	st.CreatedAt, st.UpdatedAt = unstamp(created), unstamp(updated)

	err = each(ctx, tx, `SELECT item_id, size_id, name, quantity, base_cents, unit_cents, total_cents FROM order_lines WHERE order_id=? ORDER BY position`, []any{id}, func(r *sql.Rows) error {
		var l order.Line
		pl := pricing.Line{Toppings: []pricing.Topping{}}
		if err := r.Scan(&l.Item, &l.Size, &pl.Name, &l.Quantity, &pl.BaseCents, &pl.UnitCents, &pl.TotalCents); err != nil {
			return err
		}
		pl.Quantity = l.Quantity
		l.Toppings = []string{}
		st.Order.Lines = append(st.Order.Lines, l)
		p.Lines = append(p.Lines, pl)
		return nil
	})
	if err != nil {
		return Stored{}, err
	}
	err = each(ctx, tx, `SELECT position, topping_id, name, cents FROM line_toppings WHERE order_id=? ORDER BY position, slot`, []any{id}, func(r *sql.Rows) error {
		var pos int
		var t pricing.Topping
		if err := r.Scan(&pos, &t.ID, &t.Name, &t.Cents); err != nil {
			return err
		}
		st.Order.Lines[pos].Toppings = append(st.Order.Lines[pos].Toppings, t.ID)
		p.Lines[pos].Toppings = append(p.Lines[pos].Toppings, t)
		return nil
	})
	if err != nil {
		return Stored{}, err
	}
	err = each(ctx, tx, `SELECT code, describe, applied, discount_cents, reason FROM order_promos WHERE order_id=? ORDER BY slot`, []any{id}, func(r *sql.Rows) error {
		var pr pricing.Promo
		if err := r.Scan(&pr.Code, &pr.Describe, &pr.Applied, &pr.DiscountCents, &pr.Reason); err != nil {
			return err
		}
		st.Order.PromoCodes = append(st.Order.PromoCodes, pr.Code)
		p.Promos = append(p.Promos, pr)
		return nil
	})
	if err != nil {
		return Stored{}, err
	}
	err = each(ctx, tx, `SELECT status, at FROM status_changes WHERE order_id=? ORDER BY seq`, []any{id}, func(r *sql.Rows) error {
		var c Change
		var at string
		if err := r.Scan(&c.Status, &at); err != nil {
			return err
		}
		c.At = unstamp(at)
		st.History = append(st.History, c)
		return nil
	})
	return st, err
}

// writeLines saves an order's lines, toppings and promo codes, each with
// the amount it was charged.
func writeLines(ctx context.Context, tx *sql.Tx, id string, o order.Order, p pricing.Price) error {
	for i, l := range o.Lines {
		pl := p.Lines[i]
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_lines VALUES (?,?,?,?,?,?,?,?,?)`,
			id, i, l.Item, l.Size, pl.Name, l.Quantity, pl.BaseCents, pl.UnitCents, pl.TotalCents); err != nil {
			return err
		}
		for j, t := range pl.Toppings {
			if _, err := tx.ExecContext(ctx, `INSERT INTO line_toppings VALUES (?,?,?,?,?,?)`, id, i, j, t.ID, t.Name, t.Cents); err != nil {
				return err
			}
		}
	}
	for i, pr := range p.Promos {
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_promos VALUES (?,?,?,?,?,?,?)`,
			id, i, pr.Code, pr.Describe, pr.Applied, pr.DiscountCents, pr.Reason); err != nil {
			return err
		}
	}
	return nil
}

// tx runs fn in a transaction. It commits when fn returns nil and rolls
// back otherwise, so a change is all there or not at all. The store has
// one connection, so nothing else runs until it's done.
func (s *Store) tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// each runs a query and calls fn for every row.
func each(ctx context.Context, tx *sql.Tx, query string, args []any, fn func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func unstamp(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}
