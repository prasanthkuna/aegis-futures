package binanceex

import (
	"regexp"
)

var (
	signatureQuery = regexp.MustCompile(`(?i)(signature=)[^&\s"]+`)
	apiKeyHeader   = regexp.MustCompile(`(?i)(X-MBX-APIKEY[=:]\s*)\S+`)
)

// RedactSecrets removes Binance request signatures and API keys from text that
// may be stored or shown to operators.
func RedactSecrets(s string) string {
	if s == "" {
		return s
	}
	s = signatureQuery.ReplaceAllString(s, `${1}REDACTED`)
	return apiKeyHeader.ReplaceAllString(s, `${1}REDACTED`)
}

type redactedError struct {
	msg string
	err error
}

func (e redactedError) Error() string { return e.msg }
func (e redactedError) Unwrap() error { return e.err }

// RedactError returns err with signatures removed from the message while
// preserving unwrap for deadline and API classification.
func RedactError(err error) error {
	if err == nil {
		return nil
	}
	msg := RedactSecrets(err.Error())
	if msg == err.Error() {
		return err
	}
	return redactedError{msg: msg, err: err}
}
