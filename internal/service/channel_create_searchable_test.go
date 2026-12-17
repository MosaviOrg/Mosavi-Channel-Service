package service

import "testing"

// CX-D6: create channel publicSearchEnabled -> is_searchable. Not passed defaults to true.
func TestCreateSearchable(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name string
		in   *bool
		want bool
	}{
		{"not sent keeps previous behavior (true)", nil, true},
		{"false", &no, false},
		{"true", &yes, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := createSearchable(c.in); got != c.want {
				t.Fatalf("createSearchable(%v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}
