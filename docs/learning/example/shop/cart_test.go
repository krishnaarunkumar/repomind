package shop

import "testing"

func TestTotal(t *testing.T) {
	if got := NewCart(100).Total(); got != 118 {
		t.Fatalf("got %d", got)
	}
}
