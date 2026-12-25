package ledger

import (
	"context"
	"errors"
)

var errJournalUnavailable = errors.New("order journal store unavailable")

// Journal adapts Store to execution.OrderJournal without importing execution.
type Journal struct {
	Store *Store
}

func (j Journal) RecordIntent(symbol, side, orderType, clientID string, price, qty float64, reduceOnly bool) error {
	if j.Store == nil {
		return errJournalUnavailable
	}
	return j.Store.InsertOrder(context.Background(), symbol, side, orderType, clientID, 0, price, qty, "PENDING", reduceOnly)
}

func (j Journal) RecordOutcome(clientID, status, intentState string, exchangeID int64, avgPx, filledQty, fees float64) error {
	if j.Store == nil {
		return errJournalUnavailable
	}
	return j.Store.UpdateOrderOutcome(context.Background(), clientID, status, intentState, exchangeID, avgPx, filledQty, fees)
}

func (j Journal) LookupUnresolved(symbol string) (string, error) {
	if j.Store == nil {
		return "", errJournalUnavailable
	}
	return j.Store.LookupUnresolvedOrder(context.Background(), symbol)
}

func (j Journal) LookupUnresolvedClose(symbol string) (string, error) {
	if j.Store == nil {
		return "", errJournalUnavailable
	}
	return j.Store.LookupUnresolvedClose(context.Background(), symbol)
}

func (j Journal) LookupIntent(clientID string) (int64, float64, bool, error) {
	if j.Store == nil {
		return 0, 0, false, errJournalUnavailable
	}
	return j.Store.LookupIntent(context.Background(), clientID)
}

func (j Journal) LookupIntentUpdatedAt(clientID string) (int64, error) {
	if j.Store == nil {
		return 0, errJournalUnavailable
	}
	return j.Store.LookupIntentUpdatedAt(context.Background(), clientID)
}
