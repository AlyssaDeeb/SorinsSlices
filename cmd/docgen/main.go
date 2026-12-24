// Command docgen writes the parts of the docs that come from the code: the
// README's API table, docs/openapi.json, and the data model, menu table and
// lifecycle chart in docs/DESIGN.md.
//
//	docgen          write them
//	docgen -check   fail if any of them is out of date
//
// Each part sits between a pair of GENERATED markers. Everything outside
// the markers is written by hand and is never touched.
package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/AlyssaDeeb/SorinsSlices/internal/api"
	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/money"
	"github.com/AlyssaDeeb/SorinsSlices/internal/order"
	"github.com/AlyssaDeeb/SorinsSlices/internal/store"
)

func main() {
	check := flag.Bool("check", false, "fail if a generated part is out of date, and write nothing")
	flag.Parse()
	if err := run(*check); err != nil {
		fmt.Fprintln(os.Stderr, "docgen:", err)
		os.Exit(1)
	}
}

func run(check bool) error {
	m, err := menu.Default()
	if err != nil {
		return err
	}
	model, err := dataModel()
	if err != nil {
		return err
	}
	definition, err := json.MarshalIndent(api.OpenAPI(), "", "  ")
	if err != nil {
		return err
	}

	stale := false
	write := func(path string, want []byte) error {
		have, _ := os.ReadFile(path)
		if bytes.Equal(have, want) {
			return nil
		}
		if check {
			fmt.Fprintf(os.Stderr, "docgen: %s is out of date. Run make docs.\n", path)
			stale = true
			return nil
		}
		fmt.Println("wrote", path)
		return os.WriteFile(path, want, 0o644)
	}
	fill := func(path string, parts map[string]string) error {
		doc, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for name, body := range parts {
			marks := regexp.MustCompile(`(?s)(<!-- BEGIN GENERATED: ` + name + ` -->\n).*?(<!-- END GENERATED: ` + name + ` -->)`)
			if !marks.Match(doc) {
				return fmt.Errorf("%s has no GENERATED markers for %q", path, name)
			}
			doc = marks.ReplaceAllLiteral(doc, []byte("<!-- BEGIN GENERATED: "+name+" -->\n"+body+"<!-- END GENERATED: "+name+" -->"))
		}
		return write(path, doc)
	}

	if err := write("docs/openapi.json", append(definition, '\n')); err != nil {
		return err
	}
	if err := fill("README.md", map[string]string{"api": apiTable()}); err != nil {
		return err
	}
	if err := fill("docs/DESIGN.md", map[string]string{"data-model": model, "menu": menuTable(m), "lifecycle": lifecycle()}); err != nil {
		return err
	}
	if stale {
		return fmt.Errorf("the docs don't match the code")
	}
	return nil
}

// apiTable is one row for each route the service has.
func apiTable() string {
	var b strings.Builder
	b.WriteString("| Route | Who | What it does |\n|---|---|---|\n")
	for _, r := range api.Routes {
		fmt.Fprintf(&b, "| `%s %s` | %s | %s |\n", r.Method, r.Path, r.Who, r.Summary)
	}
	return b.String()
}

// lifecycle draws the statuses and the allowed moves between them.
func lifecycle() string {
	id := func(s order.Status) string { return strings.ReplaceAll(s.Label(), " ", "") }
	var b strings.Builder
	b.WriteString("```mermaid\nstateDiagram-v2\n")
	for _, s := range order.Statuses {
		fmt.Fprintf(&b, "    state \"%s\" as %s\n", s.Label(), id(s))
	}
	first := order.Statuses[0]
	fmt.Fprintf(&b, "\n    [*] --> %s: customer sends the order\n", id(first))
	fmt.Fprintf(&b, "    %s --> %s: customer updates the order\n", id(first), id(first))
	for _, m := range order.Moves {
		fmt.Fprintf(&b, "    %s --> %s: %s\n", id(m.From), id(m.To), m.Label)
	}
	for _, s := range order.Statuses {
		if len(order.Next(s)) == 0 {
			fmt.Fprintf(&b, "    %s --> [*]\n", id(s))
		}
	}
	b.WriteString("```\n")
	return b.String()
}

// menuTable is the menu as a person reads it: what each size costs and
// what a topping costs on it, then the toppings, the tax and the codes.
func menuTable(m menu.Menu) string {
	var b strings.Builder
	b.WriteString("| Item | Base |")
	for _, t := range m.Tiers {
		fmt.Fprintf(&b, " %s topping (%s) |", t.Name, menu.Percent(t.RateBP))
	}
	b.WriteString("\n|---|---|" + strings.Repeat("---|", len(m.Tiers)) + "\n")
	line := func(name string, base int64) {
		fmt.Fprintf(&b, "| %s | %s |", name, money.Format(base))
		for _, t := range m.Tiers {
			fmt.Fprintf(&b, " %s |", money.Format(money.Share(base, t.RateBP, 10_000)))
		}
		b.WriteString("\n")
	}
	for _, it := range m.Items {
		if len(it.Sizes) == 0 {
			line(strings.ToUpper(it.Name[:1])+it.Name[1:], it.BaseCents)
		}
		for _, s := range it.Sizes {
			line(s.Name+" "+it.Name, s.BaseCents)
		}
	}
	b.WriteString("\n")
	for _, t := range m.Tiers {
		var names []string
		for _, tp := range m.Toppings {
			if tp.Tier == t.ID {
				names = append(names, tp.Name)
			}
		}
		fmt.Fprintf(&b, "- **%s:** %s.\n", t.Name, strings.Join(names, ", "))
	}
	fmt.Fprintf(&b, "- **Tax:** %s.\n", menu.Percent(m.TaxRateBP))
	for _, p := range m.Promos {
		fmt.Fprintf(&b, "- **%s:** %s.", p.Code, p.Describe())
		if c := p.Condition; c != nil {
			_, why := menu.Conditions[c.Kind](c.Amount, 0)
			fmt.Fprintf(&b, " It %s.", why)
		}
		if len(p.ConflictsWith) > 0 {
			fmt.Fprintf(&b, " It can't be used with %s.", strings.Join(p.ConflictsWith, " or "))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "- **Largest order:** %s before the discount, tax and tip.\n", money.Format(m.MaxSubtotalCents))
	return b.String()
}

// dataModel draws the menu's types, read from the Go structs, and the
// store's tables, read from a database made with the real schema.
func dataModel() (string, error) {
	var entities, links []string

	var walk func(t reflect.Type)
	seen := map[reflect.Type]bool{}
	walk = func(t reflect.Type) {
		if seen[t] {
			return
		}
		seen[t] = true
		name := strings.ToUpper(snake(t.Name()))
		var rows []string
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			ft := f.Type
			many := ft.Kind() == reflect.Slice
			if many || ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				arrow := "||--o|"
				if many {
					arrow = "||--o{"
				}
				links = append(links, fmt.Sprintf("    %s %s %s : %s", name, arrow, strings.ToUpper(snake(ft.Name())), snake(f.Name)))
				walk(ft)
				continue
			}
			kind := "string"
			if ft.Kind() == reflect.Int64 {
				kind = "int"
			}
			if many {
				kind += "_list"
			}
			rows = append(rows, fmt.Sprintf("        %s %s", kind, snake(f.Name)))
		}
		entities = append(entities, fmt.Sprintf("    %s {\n%s\n    }", name, strings.Join(rows, "\n")))
	}
	walk(reflect.TypeOf(menu.Menu{}))

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return "", err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(store.Schema); err != nil {
		return "", err
	}
	tables, err := column(db, `SELECT name FROM sqlite_master WHERE type='table' ORDER BY rowid`)
	if err != nil {
		return "", err
	}
	for _, table := range tables {
		parents, err := column(db, `SELECT DISTINCT "table" FROM pragma_foreign_key_list('`+table+`')`)
		if err != nil {
			return "", err
		}
		for _, parent := range parents {
			links = append(links, fmt.Sprintf("    %s ||--o{ %s : has", strings.ToUpper(parent), strings.ToUpper(table)))
		}
		cols, err := column(db, `SELECT lower(type) || ' ' || name || CASE WHEN pk > 0 THEN ' PK' ELSE '' END FROM pragma_table_info('`+table+`') ORDER BY cid`)
		if err != nil {
			return "", err
		}
		for i, c := range cols {
			cols[i] = "        " + strings.NewReplacer("integer ", "int ", "text ", "string ").Replace(c)
		}
		entities = append(entities, fmt.Sprintf("    %s {\n%s\n    }", strings.ToUpper(table), strings.Join(cols, "\n")))
	}
	return "```mermaid\nerDiagram\n" + strings.Join(links, "\n") + "\n\n" + strings.Join(entities, "\n") + "\n```\n", nil
}

func column(db *sql.DB, query string) ([]string, error) {
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// snake turns a Go name into snake case: MaxSubtotalCents is
// max_subtotal_cents, and TaxRateBP is tax_rate_bp.
func snake(name string) string {
	var b strings.Builder
	for i, r := range name {
		upper := r >= 'A' && r <= 'Z'
		if upper && i > 0 {
			prev := name[i-1]
			nextLower := i+1 < len(name) && name[i+1] >= 'a' && name[i+1] <= 'z'
			if (prev >= 'a' && prev <= 'z') || nextLower {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	return strings.ToLower(b.String())
}
