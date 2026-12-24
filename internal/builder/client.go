package builder

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/api"
	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
)

// Client talks to the order service over HTTP. It's the only way the
// builder and the kitchen commands reach it.
//
// A call returns an *api.Error when the service answered and refused. Any
// other error means no answer came back, so nobody knows if it worked.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// NewClient makes a client that gives up on a call after the timeout.
func NewClient(baseURL string, timeout time.Duration) *Client {
	return &Client{BaseURL: baseURL, HTTP: &http.Client{Timeout: timeout}}
}

// Menu fetches the menu and checks it, the same way the service does.
func (c *Client) Menu(ctx context.Context) (menu.Menu, error) {
	var raw json.RawMessage
	if err := c.do(ctx, "GET", "/api/v1/menu", "", nil, &raw); err != nil {
		return menu.Menu{}, err
	}
	return menu.Parse(raw)
}

// Send sends a new order under a retry key.
func (c *Client) Send(ctx context.Context, key string, req api.OrderRequest) (api.OrderResponse, error) {
	var out api.OrderResponse
	return out, c.do(ctx, "POST", "/api/v1/orders", key, req, &out)
}

// Get reads an order.
func (c *Client) Get(ctx context.Context, id string) (api.OrderResponse, error) {
	var out api.OrderResponse
	return out, c.do(ctx, "GET", "/api/v1/orders/"+id, "", nil, &out)
}

// History reads every status an order has had.
func (c *Client) History(ctx context.Context, id string) (api.OrderHistory, error) {
	var out api.OrderHistory
	return out, c.do(ctx, "GET", "/api/v1/orders/"+id+"/history", "", nil, &out)
}

// Update replaces an order that's still Not Started.
func (c *Client) Update(ctx context.Context, id string, req api.OrderRequest) (api.OrderResponse, error) {
	var out api.OrderResponse
	return out, c.do(ctx, "PUT", "/api/v1/orders/"+id, "", req, &out)
}

// Cancel cancels an order that's still Not Started.
func (c *Client) Cancel(ctx context.Context, id string) (api.OrderResponse, error) {
	var out api.OrderResponse
	return out, c.do(ctx, "POST", "/api/v1/orders/"+id+"/cancel", "", nil, &out)
}

// List is the kitchen's list of orders.
func (c *Client) List(ctx context.Context) ([]api.OrderResponse, error) {
	var out api.OrderList
	return out.Orders, c.do(ctx, "GET", "/api/v1/kitchen/orders", "", nil, &out)
}

// Advance is the kitchen moving an order to its next status.
func (c *Client) Advance(ctx context.Context, id string, to order.Status) (api.OrderResponse, error) {
	var out api.OrderResponse
	return out, c.do(ctx, "POST", "/api/v1/kitchen/orders/"+id+"/advance", "", api.AdvanceRequest{To: to}, &out)
}

func (c *Client) do(ctx context.Context, method, path, key string, body, into any) error {
	var r io.Reader
	if body != nil {
		wire, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(wire)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, r)
	if err != nil {
		return err
	}
	if key != "" {
		req.Header.Set(api.KeyHeader, key)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 400 {
		var e api.ErrorResponse
		if err := json.Unmarshal(raw, &e); err != nil || e.Error.Code == "" {
			return fmt.Errorf("The service answered %d with something that isn't one of its errors.", res.StatusCode)
		}
		e.Error.Status = res.StatusCode
		return &e.Error
	}
	return json.Unmarshal(raw, into)
}
