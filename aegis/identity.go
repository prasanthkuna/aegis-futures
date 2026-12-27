package aegis

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

func currentEnvironment() string {
	if paperModeEnabled() {
		return "paper"
	}
	if useTestnet() {
		return "demo"
	}
	return "live"
}

func accountFingerprint() string {
	key := strings.TrimSpace(binanceAPIKey())
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}
