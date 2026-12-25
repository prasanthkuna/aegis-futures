package config

import "sync"

var (
	paperMu     sync.RWMutex
	paperModeOn bool
)

func SetPaperMode(on bool) {
	paperMu.Lock()
	paperModeOn = on
	paperMu.Unlock()
}

func IsPaperMode() bool {
	paperMu.RLock()
	defer paperMu.RUnlock()
	return paperModeOn
}
