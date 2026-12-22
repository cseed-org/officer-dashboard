package money

import "testing"

func TestFormatCents(t *testing.T) {
	cases := map[int64]string{123450: "$1,234.50", 7: "$0.07", 0: "$0.00", -310: "-$3.10", 12501: "$125.01", 100000000: "$1,000,000.00"}
	for in, want := range cases {
		if got := Format(in); got != want {
			t.Errorf("Format(%d) = %q want %q", in, got, want)
		}
	}
}

func TestPurchaseTotal(t *testing.T) {
	got, err := PurchaseTotal(3, 1999, 550)
	if err != nil || got != 6547 {
		t.Fatalf("got %d, %v want 6547", got, err)
	}
	for _, c := range [][3]int64{{0, 100, 0}, {1, -1, 0}, {1, 100, -1}} {
		if _, err := PurchaseTotal(c[0], c[1], c[2]); err == nil {
			t.Errorf("PurchaseTotal(%v) should fail", c)
		}
	}
	if _, err := PurchaseTotal(10000, 1<<62, 0); err == nil {
		t.Error("overflow should fail")
	}
}
