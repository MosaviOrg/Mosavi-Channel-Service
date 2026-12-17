package repo

import "testing"

// TestEscapeLikePattern verifies LIKE wildcard escaping: \ % _ in keyword should be converted to literals,
// used with ILIKE ... ESCAPE '\' to match only as a literal substring. The escape order must be \ first, then % _, to avoid double escaping.
func TestEscapeLikePattern(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty string", "", ""},
		{"no special characters", "abc", "abc"},
		{"single percent sign", "a%b", `a\%b`},
		{"single underscore", "a_b", `a\_b`},
		{"single backslash", `a\b`, `a\\b`},
		{"underscore only", "_", `\_`},
		{"trailing percent sign", "100%", `100\%`},
		{"backslash first is not double-escaped", `\%_`, `\\\%\_`},
		{"combination", `a%_\b`, `a\%\_\\b`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := escapeLikePattern(c.in); got != c.want {
				t.Errorf("escapeLikePattern(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
