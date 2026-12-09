package ra

import (
	"net/netip"
	"testing"
)

func TestWithdrawDecision(t *testing.T) {
	prefixA := NetworkEntry{Interface: "br0", Prefix: netip.MustParsePrefix("2001:db8:a::/64")}
	prefixB := NetworkEntry{Interface: "br0", Prefix: netip.MustParsePrefix("2001:db8:b::/64")}
	otherInterface := NetworkEntry{Interface: "br1", Prefix: netip.MustParsePrefix("2001:db8:c::/64")}
	tests := []struct {
		name           string
		keep           []NetworkEntry
		wantWithdraw   bool
		wantKeepRouter bool
	}{
		{"restart keeps the same prefix", []NetworkEntry{prefixA}, false, true},
		{"profile switch on the same interface", []NetworkEntry{prefixB}, true, true},
		{"only another interface stays", []NetworkEntry{otherInterface}, true, false},
		{"down withdraws everything", nil, true, false},
	}
	for _, tt := range tests {
		withdraw, keepRouter := withdrawDecision(prefixA, tt.keep)
		if withdraw != tt.wantWithdraw || keepRouter != tt.wantKeepRouter {
			t.Fatalf("%s: withdrawDecision() = (%v, %v), want (%v, %v)", tt.name, withdraw, keepRouter, tt.wantWithdraw, tt.wantKeepRouter)
		}
	}
}
