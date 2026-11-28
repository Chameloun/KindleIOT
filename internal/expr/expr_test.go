package expr

import "testing"

func TestFormulaEvaluationAndBitwise(t *testing.T) {
	cases := []struct {
		raw     string
		formula string
		want    string
	}{
		{"2350", "", "2350"},
		{"2350", "x / 100", "23.5"},
		{"235", "x * 0.1 - 40", "-16.5"},
		{"68", "(x - 32) * 5 / 9", "20"},
		// Bitwise / byte extraction
		{"0x1A3F", "byte(x, 0)", "63"},
		{"0x1A3F", "byte(x, 1)", "26"},
		{"0x1A3F", "(x >> 8) & 0xFF", "26"},
		{"0b10110010", "bit(x, 1)", "1"},
		{"0b10110010", "bit(x, 2)", "0"},
		{"0b10110010", "bits(x, 4, 4)", "11"},
		// Signed 16-bit / 8-bit two's complement
		{"65436", "s16(x) / 10", "-10"},
		{"250", "s8(x)", "-6"},
		// Ternary & comparisons
		{"18", "(x & 0x02) ? 1 : 0", "1"},
		{"16", "(x & 0x02) != 0", "0"},
		{"ON", "x == 1 ? 100 : 0", "100"},
		// Non-numeric passes through untouched
		{"waiting", "x / 100", "waiting"},
		// Division by zero leaves raw untouched
		{"42", "x / 0", "42"},
	}

	for _, tc := range cases {
		got := Apply(tc.raw, tc.formula)
		if got != tc.want {
			t.Errorf("Apply(%q, %q) = %q, want %q", tc.raw, tc.formula, got, tc.want)
		}
	}
}

func TestValidateRejectsInvalidSyntax(t *testing.T) {
	valid := []string{"", "x / 100", "(x >> 4) & 0xF", "s16(x) * 0.1", "clamp(x, 0, 100)"}
	for _, f := range valid {
		if err := Validate(f); err != nil {
			t.Errorf("expected valid formula %q, got err: %v", f, err)
		}
	}

	invalid := []string{"x /", "foo(x)", "bit(x)", "y + 1", "(x + 1"}
	for _, f := range invalid {
		if err := Validate(f); err == nil {
			t.Errorf("expected error for invalid formula %q", f)
		}
	}
}
