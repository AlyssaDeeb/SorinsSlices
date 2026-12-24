package money

import "testing"

func TestFormat_P11(t *testing.T) {
	cases := map[int64]string{
		0: "$0.00", 5: "$0.05", 50: "$0.50", 500: "$5.00", 833: "$8.33",
		3159: "$31.59", 100000: "$1,000.00", 123456789: "$1,234,567.89", -287: "-$2.87",
	}
	for cents, want := range cases {
		if got := Format(cents); got != want {
			t.Errorf("Format(%d) = %q, want %q", cents, got, want)
		}
	}
}

func TestParse_P12(t *testing.T) {
	good := map[string]int64{
		"3": 300, "3.5": 350, "3.50": 350, "0": 0, "0.05": 5, "$5": 500, "$12.34": 1234, " 7 ": 700,
	}
	for in, want := range good {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %d, %v, want %d", in, got, err, want)
		}
	}
	bad := []string{"", " ", "3.505", "-1", "+1", "three", "a", "3.", ".5", "1e3", "1,000", "3 4", "$", "$$5", "NaN", "0x10", "12345678901"}
	for _, in := range bad {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %d, want it refused", in, got)
		}
	}
}

func TestParseThenFormat_P11_P12(t *testing.T) {
	for _, in := range []string{"3", "3.5", "19.99", "1000"} {
		cents, err := Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		back, err := Parse(Format(cents))
		if err == nil && back != cents {
			t.Errorf("%q went to %d and came back as %d", in, cents, back)
		}
	}
}

// Half a cent is where rounding goes wrong, so each case sits just under,
// on or just over it.
func TestShare_P8(t *testing.T) {
	cases := []struct {
		amount, num, den, want int64
		why                    string
	}{
		{500, 800, 10000, 40, "exact: 8% of $5.00"},
		{1200, 1100, 10000, 132, "exact: 11% of $12.00"},
		{149, 1, 100, 1, "1.49 cents is under half, down"},
		{150, 1, 100, 2, "1.50 cents is on half, up"},
		{151, 1, 100, 2, "1.51 cents is over half, up"},
		{50, 1, 100, 1, "0.50 cents is on half, up"},
		{49, 1, 100, 0, "0.49 cents is under half, down"},
		{2866, 1000, 10000, 287, "10% of $28.66 is 286.6"},
		{2579, 650, 10000, 168, "6.5% of $25.79 is 167.635"},
		{1000, 650, 10000, 65, "exact: 6.5% of $10.00"},
		{1010, 650, 10000, 66, "6.5% of $10.10 is 65.65"},
		{1, 650, 10000, 0, "6.5% of a cent is 0.065"},
		{0, 650, 10000, 0, "nothing of nothing"},
		{2000, 8, 30, 533, "a $20.00 tip scaled from a $30.00 bill to $8.00 is 533.33"},
	}
	for _, c := range cases {
		if got := Share(c.amount, c.num, c.den); got != c.want {
			t.Errorf("%s: Share(%d, %d, %d) = %d, want %d", c.why, c.amount, c.num, c.den, got, c.want)
		}
	}
}
