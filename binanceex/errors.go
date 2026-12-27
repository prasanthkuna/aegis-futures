package binanceex

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// APIError is a Binance REST error with HTTP status and body.
type APIError struct {
	Method             string
	Path               string
	Status             int
	Body               string
	UnknownExecution   bool
	ServiceUnavailable bool
	RetryAfter         time.Duration
	RateLimited        bool
	IPBanned           bool
}

func (e *APIError) Error() string {
	if e == nil {
		return "binance api error"
	}
	return fmt.Sprintf("binance %s %s: %d %s", e.Method, e.Path, e.Status, e.Body)
}

// IsUnknownExecution reports HTTP 503 "Unknown error..." where fill status must be reconciled.
func IsUnknownExecution(err error) bool {
	var api *APIError
	if errors.As(err, &api) {
		return api.UnknownExecution
	}
	return false
}

func classifyHTTPError(method, path string, status int, body string) error {
	api := &APIError{Method: method, Path: path, Status: status, Body: body}
	if status == http.StatusServiceUnavailable {
		low := strings.ToLower(body)
		if strings.Contains(low, "unknown error") {
			api.UnknownExecution = true
		} else {
			api.ServiceUnavailable = true
		}
	}
	if status == http.StatusTooManyRequests || strings.Contains(body, "-1003") {
		api.RateLimited = true
	}
	if status == 418 {
		api.IPBanned = true
		api.RateLimited = true
	}
	return api
}

// IsRateLimited reports HTTP 429/418 or Binance -1003.
func IsRateLimited(err error) bool {
	var api *APIError
	if errors.As(err, &api) {
		return api.RateLimited || api.IPBanned || api.Status == http.StatusTooManyRequests || api.Status == 418
	}
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "-1003") || strings.Contains(s, "Too many requests") || strings.Contains(s, " 429 ")
}

// IsTransientReadError reports a retryable signed/public read failure that
// must not by itself flatten a protected position or trip the kill switch.
func IsTransientReadError(err error) bool {
	if err == nil {
		return false
	}
	if IsRateLimited(err) {
		return true
	}
	var api *APIError
	if errors.As(err, &api) {
		return api.ServiceUnavailable || api.Status >= 500 || api.UnknownExecution
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "timeout") || strings.Contains(s, "temporar") || strings.Contains(s, "connection reset") || strings.Contains(s, "deadline exceeded")
}

// IsNoNeedMarginChange reports Binance -4046 (already the requested margin type).
func IsNoNeedMarginChange(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "-4046") || strings.Contains(strings.ToLower(s), "no need to change margin type")
}

// IsOrderDoesNotExist reports an explicit Binance -2013 "Order does not exist".
// Generic "unknown order" / -2011 cancel rejects are not treated as proof of absence.
func IsOrderDoesNotExist(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	low := strings.ToLower(s)
	return strings.Contains(s, "-2013") || strings.Contains(low, "order does not exist")
}

// IsOrderNotFound reports Binance -2013 (order does not exist).
func IsOrderNotFound(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	low := strings.ToLower(s)
	return strings.Contains(s, "-2013") || strings.Contains(low, "order does not exist") || strings.Contains(low, "unknown order")
}

// IsCancelRejected reports Binance -2011 (cancel rejected / unknown order).
func IsCancelRejected(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "-2011") || strings.Contains(strings.ToLower(s), "unknown order sent")
}

// IsDefiniteReject reports a placement error where the exchange confirmed the
// order was never accepted. Timeouts, transport failures, HTTP 5xx, and
// unknown-execution responses are not definite rejects.
func IsDefiniteReject(err error) bool {
	if err == nil {
		return false
	}
	var api *APIError
	if !errors.As(err, &api) {
		return false
	}
	if api.UnknownExecution || api.ServiceUnavailable || api.Status >= 500 {
		return false
	}
	return api.Status >= 400 && api.Status < 500
}
