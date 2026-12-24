package api

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
)

// what each status an answer can have means.
var statusMeaning = map[int]string{
	200: "It worked. For a new order, this is a retry and the order was made earlier.",
	201: "The order was made.",
	404: "No order has that ID.",
	409: "The move isn't allowed from the order's status, the totals don't agree, or the retry key was used for a different order.",
	422: "The request is wrong. Every problem is listed in details.",
}

// OpenAPI describes every route in Routes as an OpenAPI 3.1 document. It's
// made from the same list the server runs, so the two can't disagree (A4).
func OpenAPI() map[string]any {
	paths := map[string]any{}
	for _, route := range Routes {
		op := map[string]any{"summary": route.Summary, "tags": []string{route.Who}}
		var params []any
		if strings.Contains(route.Path, "{id}") {
			params = append(params, map[string]any{"name": "id", "in": "path", "required": true,
				"description": "The order's ID.", "schema": map[string]any{"type": "string", "format": "uuid"}})
		}
		if route.Method == "POST" && route.Path == "/api/v1/orders" {
			params = append(params, map[string]any{"name": KeyHeader, "in": "header", "required": true,
				"description": "The retry key. Sending the same key again returns the same order.", "schema": map[string]any{"type": "string"}})
		}
		if params != nil {
			op["parameters"] = params
		}
		if route.Request != nil {
			op["requestBody"] = map[string]any{"required": true, "content": jsonOf(route.Request)}
		}
		responses := map[string]any{}
		for _, status := range route.Statuses {
			res := map[string]any{"description": statusMeaning[status]}
			switch {
			case status >= 400:
				res["content"] = jsonOf(ErrorResponse{})
			case route.Response != nil:
				res["content"] = jsonOf(route.Response)
			}
			responses[fmt.Sprint(status)] = res
		}
		op["responses"] = responses

		methods, _ := paths[route.Path].(map[string]any)
		if methods == nil {
			methods = map[string]any{}
			paths[route.Path] = methods
		}
		methods[strings.ToLower(route.Method)] = op
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "Sorin's Slices order service",
			"version":     "1",
			"description": "Money is whole cents. Every error has the same shape: a code, a message and a list of details.",
		},
		"servers": []any{map[string]any{"url": "http://localhost:8080"}},
		"paths":   paths,
	}
}

func jsonOf(example any) map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": schema(reflect.TypeOf(example))}}
}

// schema describes a Go type the way its JSON looks.
func schema(t reflect.Type) map[string]any {
	switch t {
	case reflect.TypeOf(time.Time{}):
		return map[string]any{"type": "string", "format": "date-time"}
	case reflect.TypeOf(order.Status("")):
		values := make([]string, len(order.Statuses))
		for i, s := range order.Statuses {
			values[i] = string(s)
		}
		return map[string]any{"type": "string", "enum": values}
	case reflect.TypeOf(menu.Item{}):
		// An item writes its own JSON: sizes, or a price of its own.
		return map[string]any{"type": "object", "required": []string{"id", "name"}, "properties": map[string]any{
			"id": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"},
			"base_cents": map[string]any{"type": "integer", "description": "Only when the item has no sizes."},
			"sizes":      map[string]any{"type": "array", "items": schema(reflect.TypeOf(menu.Size{}))},
		}}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return schema(t.Elem())
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Slice:
		return map[string]any{"type": "array", "items": schema(t.Elem())}
	case reflect.Struct:
		props := map[string]any{}
		var required []string
		fields(t, props, &required)
		s := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	return map[string]any{}
}

// fields adds a struct's JSON fields to props. An embedded struct's fields
// are its parent's, the way encoding/json writes them.
func fields(t reflect.Type, props map[string]any, required *[]string) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		name, opts, _ := strings.Cut(tag, ",")
		switch {
		case name == "-":
			continue
		case f.Anonymous && name == "":
			fields(f.Type, props, required)
			continue
		}
		props[name] = schema(f.Type)
		if !strings.Contains(opts, "omitempty") && f.Type.Kind() != reflect.Pointer {
			*required = append(*required, name)
		}
	}
}
