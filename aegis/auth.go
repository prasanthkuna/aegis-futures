package aegis

import (
	"crypto/subtle"
	"strings"

	"encore.dev/beta/errs"
)

func adminToken() string {
	return strings.TrimSpace(secrets.AegisAdminToken)
}

func isDevEnv() bool {
	env := strings.ToLower(strings.TrimSpace(aegisEnv()))
	return env == "" || env == "development" || env == "dev" || env == "local"
}

func extractBearer(authorization, headerToken string) string {
	if t := strings.TrimSpace(headerToken); t != "" {
		return t
	}
	authz := strings.TrimSpace(authorization)
	if authz == "" {
		return ""
	}
	const prefix = "bearer "
	if len(authz) >= len(prefix) && strings.EqualFold(authz[:len(prefix)], prefix) {
		return strings.TrimSpace(authz[len(prefix):])
	}
	return authz
}

// CheckAdminToken enforces constant-time admin auth. Fail closed when the
// configured token is unset outside development.
func CheckAdminToken(expected, provided, env string) error {
	expected = strings.TrimSpace(expected)
	provided = strings.TrimSpace(provided)
	dev := false
	e := strings.ToLower(strings.TrimSpace(env))
	if e == "" || e == "development" || e == "dev" || e == "local" {
		dev = true
	}
	if expected == "" {
		if dev {
			return nil
		}
		return &errs.Error{Code: errs.Unauthenticated, Message: "admin token unset"}
	}
	if provided == "" {
		return &errs.Error{Code: errs.Unauthenticated, Message: "missing admin token"}
	}
	if subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) != 1 {
		return &errs.Error{Code: errs.Unauthenticated, Message: "invalid admin token"}
	}
	return nil
}

type adminHeaders struct {
	Authorization string
	Token         string
}

func requireAdmin(authorization, headerToken string) error {
	return CheckAdminToken(adminToken(), extractBearer(authorization, headerToken), aegisEnv())
}
