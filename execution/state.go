package execution

import (
	"errors"
	"fmt"
)

const (
	StatePending = "PENDING"
	StateUnknown = "UNKNOWN"
	StateFilled  = "FILLED"
	StateFailed  = "FAILED"
	StateOpen    = "OPEN"
)

// ErrUnknownExecution is returned when an order may have been submitted but
// the exchange outcome cannot yet be confirmed. Callers must not mint a new
// client order ID or retry blindly.
var ErrUnknownExecution = errors.New("order execution status UNKNOWN")

type UnknownError struct {
	ClientOrderID string
	Symbol        string
	Cause         error
}

func (e *UnknownError) Error() string {
	if e == nil {
		return ErrUnknownExecution.Error()
	}
	if e.Cause != nil {
		return fmt.Sprintf("UNKNOWN execution for %s %s: %v", e.Symbol, e.ClientOrderID, e.Cause)
	}
	return fmt.Sprintf("UNKNOWN execution for %s %s", e.Symbol, e.ClientOrderID)
}

func (e *UnknownError) Unwrap() error { return ErrUnknownExecution }

func IsUnknown(err error) bool {
	return errors.Is(err, ErrUnknownExecution)
}

// OrderJournal persists deterministic client order IDs before submission.
type OrderJournal interface {
	RecordIntent(symbol, side, orderType, clientID string, price, qty float64, reduceOnly bool) error
	RecordOutcome(clientID, status, intentState string, exchangeID int64, avgPx, filledQty, fees float64) error
	LookupUnresolved(symbol string) (clientID string, err error)
}
