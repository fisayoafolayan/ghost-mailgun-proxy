package mailpit

import "testing"

func TestParseAddress(t *testing.T) {
	cases := []struct {
		in   string
		want Address
	}{
		{`"Digest" <hello@example.com>`, Address{Name: "Digest", Email: "hello@example.com"}},
		{`Digest <hello@example.com>`, Address{Name: "Digest", Email: "hello@example.com"}},
		{`hello@example.com`, Address{Email: "hello@example.com"}},
		{`  spaced@example.com  `, Address{Email: "spaced@example.com"}},
	}
	for _, c := range cases {
		if got := ParseAddress(c.in); got != c.want {
			t.Errorf("ParseAddress(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}
