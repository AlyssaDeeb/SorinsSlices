// Package api is the order service's HTTP side: the routes under /api/v1,
// the checks on what's sent, and the one shape every error has.
//
// The routes are listed once, in Routes. The server, the OpenAPI
// definition and the README's table are all made from that list (A4).
//
// It deliberately has no sign-in. The kitchen's routes sit together under
// /api/v1/kitchen/, which is what a kitchen role would unlock (A3).
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/money"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/pricing"
	"github.com/AlyssaDeeb/SorinsSlices/internal/store"
)

// KeyHeader carries the retry key on a new order (R1).
const KeyHeader = "Idempotency-Key"

// OrderRequest is what the builder sends: the order, and the total it
// showed the customer (P10).
type OrderRequest struct {
	order.Order
	ShownTotalCents *int64 `json:"shown_total_cents"`
}

// OrderResponse is an order as the service answers with it.
type OrderResponse struct {
	ID          string        `json:"id"`
	Status      order.Status  `json:"status"`
	StatusLabel string        `json:"status_label"`
	Order       order.Order   `json:"order"`
	Price       pricing.Price `json:"price"`
}

// OrderHistory is every status an order has had, oldest first (L7).
type OrderHistory struct {
	ID          string         `json:"id"`
	Status      order.Status   `json:"status"`
	StatusLabel string         `json:"status_label"`
	History     []store.Change `json:"history"`
}

// OrderList is the kitchen's list of orders.
type OrderList struct {
	Orders []OrderResponse `json:"orders"`
}

// AdvanceRequest is the kitchen moving an order to its next status.
type AdvanceRequest struct {
	To order.Status `json:"to"`
}

// ErrorResponse is the one shape every error has (A2).
type ErrorResponse struct {
	Error Error `json:"error"`
}

// Error is what went wrong: a code for programs, a message for people and
// the details behind it.
type Error struct {
	Status  int      `json:"-"`
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Details []string `json:"details"`
}

func (e *Error) Error() string { return e.Message }

// The codes an error can have.
const (
	CodeNotFound      = "not_found"
	CodeBadRequest    = "bad_request"
	CodeMissingKey    = "missing_key"
	CodeInvalidOrder  = "invalid_order"
	CodeTotalMismatch = "total_mismatch"
	CodeNotAllowed    = "not_allowed"
	CodeKeyReused     = "key_reused"
	CodeInternal      = "internal"
)

// Route is one route: what it is, who it's for and what handles it.
type Route struct {
	Method  string
	Path    string
	Who     string
	Summary string
	// Examples of what goes in and what comes out, for the API definition.
	Request  any
	Response any
	// The statuses it can answer with, the first being success.
	Statuses []int
	handle   func(s *Server, w http.ResponseWriter, r *http.Request) (int, any, error)
}

// Who a route is for.
const (
	Anyone   = "Anyone"
	Customer = "Customer"
	Kitchen  = "Kitchen"
)

// Routes is every route the service has. Nothing else adds one.
var Routes []Route

// The list is filled in here because the first route serves the definition,
// which is itself made from the list.
func init() {
	Routes = []Route{
		{"GET", "/api/v1/openapi.json", Anyone, "This API's definition, in OpenAPI.", nil, nil, []int{200}, (*Server).openAPI},
		{"GET", "/api/v1/menu", Customer, "The menu the builder prices with.", nil, menu.Menu{}, []int{200}, (*Server).getMenu},
		{"POST", "/api/v1/orders", Customer, "Sends an order and returns its ID.", OrderRequest{}, OrderResponse{}, []int{201, 200, 409, 422}, (*Server).create},
		{"GET", "/api/v1/orders/{id}", Customer, "The order and its status.", nil, OrderResponse{}, []int{200, 404}, (*Server).get},
		{"GET", "/api/v1/orders/{id}/history", Customer, "Every status the order has had, with the time of each.", nil, OrderHistory{}, []int{200, 404}, (*Server).history},
		{"PUT", "/api/v1/orders/{id}", Customer, "Replaces the order, while it's Not Started.", OrderRequest{}, OrderResponse{}, []int{200, 404, 409, 422}, (*Server).update},
		{"POST", "/api/v1/orders/{id}/cancel", Customer, "Cancels it, while it's Not Started.", nil, OrderResponse{}, []int{200, 404, 409}, (*Server).cancel},
		{"GET", "/api/v1/kitchen/orders", Kitchen, "Lists the orders.", nil, OrderList{}, []int{200}, (*Server).list},
		{"POST", "/api/v1/kitchen/orders/{id}/advance", Kitchen, "Moves an order to the next status.", AdvanceRequest{}, OrderResponse{}, []int{200, 404, 409, 422}, (*Server).advance},
	}
}

// Server answers the routes from a menu and a store.
type Server struct {
	menu  menu.Menu
	store *store.Store
	log   *slog.Logger
	now   func() time.Time
}

// New makes a server. The clock is passed in, and is only used to time
// requests for the log.
func New(m menu.Menu, s *store.Store, log *slog.Logger, now func() time.Time) *Server {
	return &Server{menu: m, store: s, log: log, now: now}
}

// Handler is the whole service as one http.Handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, route := range Routes {
		mux.HandleFunc(route.Method+" "+route.Path, s.serve(route))
	}
	// Anything else gets the same error shape as everything else.
	mux.HandleFunc("/", s.serve(Route{Path: "none", handle: func(*Server, http.ResponseWriter, *http.Request) (int, any, error) {
		return 0, nil, &Error{Status: 404, Code: CodeNotFound, Message: "There's nothing at that address."}
	}}))
	return mux
}

// serve runs a route, writes its answer as JSON and logs one line (A6).
func (s *Server) serve(route Route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		began := s.now()
		status, body, err := route.handle(s, w, r)
		attrs := []any{"method", r.Method, "route", route.Path, "path", r.URL.Path}
		if id := r.PathValue("id"); id != "" {
			attrs = append(attrs, "order_id", id)
		}
		if err != nil {
			e := translate(err)
			status, body = e.Status, ErrorResponse{Error: *e}
			attrs = append(attrs, "code", e.Code, "message", e.Message)
			if e.Status >= 500 {
				attrs = append(attrs, "cause", err.Error())
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)

		attrs = append(attrs, "status", status, "duration_ms", s.now().Sub(began).Milliseconds())
		if status >= 500 {
			s.log.Error("request", attrs...)
		} else {
			s.log.Info("request", attrs...)
		}
	}
}

// translate turns any error into the one error shape. It's the only place
// a store error becomes an HTTP status.
func translate(err error) *Error {
	var e *Error
	var wrong *store.StatusError
	switch {
	case errors.As(err, &e):
	case errors.Is(err, store.ErrNotFound):
		e = &Error{Status: 404, Code: CodeNotFound, Message: "No order has that ID."}
	case errors.Is(err, store.ErrKeyReused):
		e = &Error{Status: 409, Code: CodeKeyReused, Message: "That retry key was already used for a different order."}
	case errors.As(err, &wrong):
		// The customer asked to change or cancel, or the kitchen asked
		// for a move. Either way the answer names what is allowed (L2).
		e = &Error{Status: 409, Code: CodeNotAllowed, Details: []string{order.Allowed(wrong.Current)}}
		switch wrong.Wanted {
		case "", order.Cancelled:
			what := "changed"
			if wrong.Wanted == order.Cancelled {
				what = "cancelled"
			}
			e.Message = fmt.Sprintf("This order is %s, so it can no longer be %s.", wrong.Current.Label(), what)
			e.Details = append([]string{fmt.Sprintf("Your order is already %s, and changes are no longer allowed.", wrong.Current.Label())}, e.Details...)
		default:
			e.Message = fmt.Sprintf("This order is %s, so it can't be moved to %s.", wrong.Current.Label(), wrong.Wanted.Label())
		}
	default:
		e = &Error{Status: 500, Code: CodeInternal, Message: "Something went wrong on our side. Nothing was changed."}
	}
	if e.Details == nil {
		e.Details = []string{}
	}
	return e
}

func (s *Server) openAPI(http.ResponseWriter, *http.Request) (int, any, error) {
	return 200, OpenAPI(), nil
}

func (s *Server) getMenu(http.ResponseWriter, *http.Request) (int, any, error) {
	return 200, s.menu, nil
}

func (s *Server) create(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	key := strings.TrimSpace(r.Header.Get(KeyHeader))
	if key == "" {
		return 0, nil, &Error{Status: 422, Code: CodeMissingKey, Message: "A new order needs an " + KeyHeader + " header, so a retry can't make a second order."}
	}
	var req OrderRequest
	if err := read(r, &req); err != nil {
		return 0, nil, err
	}
	o, hash := tidy(req.Order)
	// A retry is answered before anything is priced, so it gets the order
	// it made even if the menu has changed since.
	if old, err := s.store.ByKey(r.Context(), key); err == nil {
		if old.Hash != hash {
			return 0, nil, store.ErrKeyReused
		}
		return 200, respond(old), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return 0, nil, err
	}
	price, err := s.price(o, req.ShownTotalCents)
	if err != nil {
		return 0, nil, err
	}
	st, created, err := s.store.Create(r.Context(), key, hash, o, price)
	if err != nil {
		return 0, nil, err
	}
	if !created {
		return 200, respond(st), nil
	}
	s.log.Info("status changed", "order_id", st.ID, "to", st.Status, "by", order.Customer, "total_cents", st.Price.TotalCents)
	return 201, respond(st), nil
}

func (s *Server) get(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	st, err := s.store.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	return 200, respond(st), nil
}

func (s *Server) history(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	st, err := s.store.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	return 200, OrderHistory{ID: st.ID, Status: st.Status, StatusLabel: st.Status.Label(), History: st.History}, nil
}

func (s *Server) update(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	var req OrderRequest
	if err := read(r, &req); err != nil {
		return 0, nil, err
	}
	o, hash := tidy(req.Order)
	// Looked up first, so an order that isn't there or can't be changed
	// says so before its new contents are judged.
	old, err := s.store.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	if !old.Status.Editable() {
		return 0, nil, &store.StatusError{Current: old.Status}
	}
	price, err := s.price(o, req.ShownTotalCents)
	if err != nil {
		return 0, nil, err
	}
	st, err := s.store.Update(r.Context(), old.ID, hash, o, price)
	if err != nil {
		return 0, nil, err
	}
	s.log.Info("order updated", "order_id", st.ID, "total_cents", st.Price.TotalCents)
	return 200, respond(st), nil
}

func (s *Server) cancel(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	return s.move(r, order.Cancelled, order.Customer)
}

func (s *Server) list(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	all, err := s.store.List(r.Context())
	if err != nil {
		return 0, nil, err
	}
	out := OrderList{Orders: []OrderResponse{}}
	for _, st := range all {
		out.Orders = append(out.Orders, respond(st))
	}
	return 200, out, nil
}

func (s *Server) advance(_ http.ResponseWriter, r *http.Request) (int, any, error) {
	var req AdvanceRequest
	if err := read(r, &req); err != nil {
		return 0, nil, err
	}
	// The kitchen can only ask for a status the kitchen is allowed to set.
	var can []string
	ok := false
	for _, m := range order.Moves {
		if m.By == order.Kitchen {
			can = append(can, string(m.To))
			ok = ok || m.To == req.To
		}
	}
	if !ok {
		return 0, nil, &Error{Status: 422, Code: CodeBadRequest,
			Message: fmt.Sprintf("%q isn't a status the kitchen can move an order to.", req.To),
			Details: []string{"The kitchen can move an order to " + strings.Join(can, ", ") + "."}}
	}
	return s.move(r, req.To, order.Kitchen)
}

func (s *Server) move(r *http.Request, to order.Status, by string) (int, any, error) {
	st, moved, err := s.store.Move(r.Context(), r.PathValue("id"), to)
	if err != nil {
		return 0, nil, err
	}
	if moved {
		s.log.Info("status changed", "order_id", st.ID, "to", to, "by", by)
	}
	return 200, respond(st), nil
}

// price works out an order's price and refuses it if anything's wrong with
// it, or if its total isn't the one the customer was shown.
func (s *Server) price(o order.Order, shown *int64) (pricing.Price, error) {
	p := pricing.Calculate(s.menu, o)
	if len(p.Problems) > 0 {
		e := &Error{Status: 422, Code: CodeInvalidOrder, Message: "This order can't be taken as it is."}
		for _, pr := range p.Problems {
			e.Details = append(e.Details, pr.Message)
		}
		return p, e
	}
	if shown == nil {
		return p, &Error{Status: 422, Code: CodeBadRequest, Message: "This order needs shown_total_cents, the total the customer was shown."}
	}
	if *shown != p.TotalCents {
		return p, &Error{Status: 409, Code: CodeTotalMismatch,
			Message: "This order's total has changed since it was shown, so nothing was ordered.",
			Details: []string{"The total shown was " + money.Format(*shown) + ".", "The total is now " + money.Format(p.TotalCents) + "."}}
	}
	return p, nil
}

// tidy puts an order in one form, so the same order always has the same
// hash: codes as the menu spells them, and lists that are never null.
func tidy(o order.Order) (order.Order, string) {
	o = o.Clone()
	for i, c := range o.PromoCodes {
		o.PromoCodes[i] = menu.Code(c)
	}
	for i := range o.Lines {
		if o.Lines[i].Toppings == nil {
			o.Lines[i].Toppings = []string{}
		}
	}
	wire, _ := json.Marshal(o)
	sum := sha256.Sum256(wire)
	return o, hex.EncodeToString(sum[:])
}

func respond(st store.Stored) OrderResponse {
	return OrderResponse{ID: st.ID, Status: st.Status, StatusLabel: st.Status.Label(), Order: st.Order, Price: st.Price}
}

// read decodes a JSON body strictly. A field it doesn't know, a value of
// the wrong type or anything after the JSON is refused, with a message
// that says which (P12).
func read(r *http.Request, into any) error {
	bad := func(format string, args ...any) error {
		return &Error{Status: 422, Code: CodeBadRequest, Message: fmt.Sprintf(format, args...)}
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		var wrongType *json.UnmarshalTypeError
		switch {
		case errors.As(err, &wrongType):
			return bad("%q is the wrong kind of value. It has to be %s, and it was %s.", wrongType.Field, kind(wrongType.Type.Kind().String()), wrongType.Value)
		case errors.Is(err, io.EOF):
			return bad("The request has no body. It has to be JSON.")
		case strings.Contains(err.Error(), "unknown field"):
			return bad("The request has %s.", strings.TrimPrefix(err.Error(), "json: "))
		default:
			return bad("The request isn't JSON this service can read.")
		}
	}
	if dec.More() {
		return bad("The request has something after its JSON.")
	}
	return nil
}

// kind says a Go kind in everyday words.
func kind(k string) string {
	switch {
	case strings.HasPrefix(k, "int"):
		return "a whole number"
	case k == "string":
		return "text"
	case k == "slice":
		return "a list"
	case k == "struct":
		return "an object"
	}
	return "a " + k
}
