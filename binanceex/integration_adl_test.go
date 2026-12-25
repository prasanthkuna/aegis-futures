//go:build integration

package binanceex

import (
	"context"
	"testing"
	"time"
)

func TestSignedTestnetADLQuantile(t *testing.T) {
	c := testnetClient(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rows, err := c.ADLQuantile(ctx, "")
	if err != nil {
		t.Fatalf("adlQuantile: %v", err)
	}
	for _, r := range rows {
		if r.Symbol == "" {
			t.Fatalf("adlQuantile row without symbol: %+v", r)
		}
		for side, q := range r.ADLQuantile {
			if q < 0 || q > 4 {
				t.Fatalf("%s %s quantile %d outside 0..4", r.Symbol, side, q)
			}
		}
	}
	unsigned := NewClientWithNetwork("", "", c.Network())
	if _, err := unsigned.ADLQuantile(ctx, "BTCUSDT"); err == nil {
		t.Fatal("adlQuantile without credentials must report unavailable")
	}
}
