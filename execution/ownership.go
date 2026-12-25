package execution

import "strings"

// Aegis client-order-ID prefixes. Kill/cancel/flatten must only touch these.
const (
	PrefixEntry   = "ae"
	PrefixStop    = "sl"
	PrefixTP      = "tp"
	PrefixFlatten = "fl"
)

func IsAegisClientOrderID(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return false
	}
	for _, p := range []string{PrefixEntry + "_", PrefixStop + "_", PrefixTP + "_", PrefixFlatten + "_"} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}
