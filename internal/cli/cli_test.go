package cli

import "testing"

// Under `go test` stdin is not a terminal, which is exactly the agent case.
func TestDecideNeverPromptsWithoutATerminal(t *testing.T) {
	cases := []struct {
		n           int
		dryRun, yes bool
		apply       bool
	}{
		{0, false, true, false},
		{3, true, true, false}, // --dry-run wins over --yes
		{3, false, true, true},
		{3, false, false, false},
	}
	for _, c := range cases {
		apply, why := Decide(c.n, c.dryRun, c.yes, "Delete?")
		if apply != c.apply {
			t.Errorf("%+v: apply=%v (%s)", c, apply, why)
		}
		if !apply && c.n > 0 && why == "" {
			t.Errorf("%+v: not applied without a reason", c)
		}
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1 << 30: "1.0 GiB"} {
		if got := HumanBytes(n); got != want {
			t.Errorf("%d: got %s, want %s", n, got, want)
		}
	}
}
