// Package money holds amounts as whole cents. It has the one function that
// prints an amount, the one that reads a typed amount, and the one rounding rule.
//
// It deliberately has no float anywhere, and no currency other than dollars.
package money

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Format prints cents as dollars and whole cents, like $8.33 or -$2.87 (P11).
func Format(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	dollars := strconv.FormatInt(cents/100, 10)
	// Group the dollars in threes: 100000 becomes 100,000.
	for i := len(dollars) - 3; i > 0; i -= 3 {
		dollars = dollars[:i] + "," + dollars[i:]
	}
	return fmt.Sprintf("%s$%s.%02d", sign, dollars, cents%100)
}

// typed is what a person may type for an amount: an optional $, digits, and
// an optional point with one or two more digits (P12).
var typed = regexp.MustCompile(`^\$?(\d{1,9})(?:\.(\d{1,2}))?$`)

// Parse reads a typed dollar amount into cents. It refuses anything that
// isn't plainly an amount: a sign, a third decimal place, letters or nothing.
func Parse(s string) (int64, error) {
	m := typed.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fmt.Errorf("%q isn't an amount. Type dollars and cents, like 3 or 3.50.", s)
	}
	dollars, _ := strconv.ParseInt(m[1], 10, 64)
	cents := int64(0)
	if m[2] != "" {
		cents, _ = strconv.ParseInt(m[2], 10, 64)
		if len(m[2]) == 1 {
			cents *= 10
		}
	}
	return dollars*100 + cents, nil
}

// Share returns amount times num over den, rounded half up to the cent (P8).
// All three are zero or more, and den is more than zero.
func Share(amount, num, den int64) int64 {
	return (amount*num + den/2) / den
}
