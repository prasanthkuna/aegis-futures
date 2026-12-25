//go:build integration

package execution

import (
	"context"
	"os"
	"testing"
	"time"

	"encore.app/binanceex"
	"encore.app/ledger"
	"encore.app/model"
)

func publicTestnetClient(t *testing.T) *binanceex.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	net := binanceex.ResolveNetwork(ctx, true)
	c := binanceex.NewClientWithNetwork("", "", net)
	if err := c.LoadExchangeFilters(ctx); err != nil {
		t.Fatalf("exchangeInfo: %v", err)
	}
	return c
}

func TestPlaceEntryJournalWriteFailureFailsClosed(t *testing.T) {
	store, db := openJournal(t)
	c := publicTestnetClient(t)
	svc := New(c)
	svc.SetJournal(ledger.Journal{Store: store})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := svc.EnsureReady(ctx, "BTCUSDT"); err != nil {
		t.Fatal(err)
	}
	bt, err := c.BookTicker(ctx, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	last := binanceex.ParseFloat(bt.AskPrice)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	before := svc.LiveOrderAttempts()
	_, err = svc.PlaceEntry(ctx, EntryRequest{Symbol: "BTCUSDT", Side: model.SideLong, Quantity: 0.002, LimitPrice: last})
	if err == nil {
		t.Fatal("expected PlaceEntry to fail closed when the Postgres journal write fails")
	}
	if svc.LiveOrderAttempts() != before {
		t.Fatalf("journal failure submitted %d live orders", svc.LiveOrderAttempts()-before)
	}
	if os.Getenv("DATABASE_URL") == "" {
		t.Logf("journal fail-closed error: %v", err)
	}
}
