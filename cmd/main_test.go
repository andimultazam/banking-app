package main

import (
	"strings"
	"testing"
)

// session runs a script through the real wiring and returns everything printed.
func session(t *testing.T, script string) (string, int) {
	t.Helper()
	// Exercise the generated wiring, not a hand-rolled copy of it.
	service := initBank()

	var out strings.Builder
	code := run(service, strings.NewReader(script), &out)
	return out.String(), code
}

// The tier an account is opened on selects its fee schedule, resolved per
// withdrawal by the registry rather than fixed when the process started.
func TestSessionPricesByTier(t *testing.T) {
	tests := map[string]struct{ tier, want string }{
		"standard pays over the threshold": {"STANDARD", "alice: 399.00 USD"},
		"premium pays a flat fee":          {"PREMIUM", "alice: 399.00 USD"},
		"vip pays nothing":                 {"VIP", "alice: 400.00 USD"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, code := session(t, `
open alice USD `+tt.tier+`
deposit alice 1000.00 USD
withdraw alice 600.00 USD
`)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0\n%s", code, out)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("output missing %q:\n%s", tt.want, out)
			}
		})
	}
}

// A STANDARD withdrawal under the threshold is free; over it is not.
func TestSessionStandardTierThreshold(t *testing.T) {
	out, code := session(t, `
open alice USD
deposit alice 1000.00 USD
withdraw alice 500.00 USD
withdraw alice 500.00 USD
`)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\n%s", code, out)
	}
	// 1000 - 500 free, then 500 more with nothing left to pay a fee from is
	// still fine at exactly the threshold.
	for _, want := range []string{"alice: 500.00 USD", "alice: 0.00 USD"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestSessionRejectsUnknownTier(t *testing.T) {
	out, code := session(t, "open alice USD PLATINUM")
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out, "tier") {
		t.Errorf("output missing a tier error:\n%s", out)
	}
}
