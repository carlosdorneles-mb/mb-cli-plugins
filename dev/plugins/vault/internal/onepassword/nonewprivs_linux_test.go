package onepassword

import "testing"

func TestHasNoNewPrivs(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]bool{
		"Name:\tvault\nNoNewPrivs:\t1\nSeccomp:\t0\n": true,
		"Name:\tvault\nNoNewPrivs:\t0\nSeccomp:\t0\n": false,
		"Name:\tvault\n": false,
		"":               false,
	} {
		if got := hasNoNewPrivs([]byte(status)); got != want {
			t.Errorf("%q = %v", status, got)
		}
	}
}
