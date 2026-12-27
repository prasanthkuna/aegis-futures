package aegis

import (
	"context"
	"sort"
	"sync"
	"time"

	"encore.app/binanceex"
)

const (
	adlCacheTTL     = 60 * time.Second
	adlFetchTimeout = 3 * time.Second
	adlWarnQuantile = 3
)

// ADLStatus surfaces Binance auto-deleveraging queue risk (/fapi/v1/adlQuantile).
type ADLStatus struct {
	Available bool                      `json:"available"`
	Quantiles map[string]map[string]int `json:"quantiles,omitempty"`
	MaxQuant  int                       `json:"maxQuantile"`
	Warning   string                    `json:"warning,omitempty"`
	Reason    string                    `json:"reason,omitempty"`
	FetchedAt time.Time                 `json:"fetchedAt,omitempty"`
}

type adlCache struct {
	mu   sync.Mutex
	last ADLStatus
	at   time.Time
}

var adlState adlCache

func (s *Service) adlStatus(ctx context.Context) ADLStatus {
	if paperModeEnabled() {
		return ADLStatus{Reason: "paper mode: no signed exchange client"}
	}
	if s.rt == nil || s.rt.Execution == nil || s.rt.Execution.Client == nil || !s.rt.Execution.Client.HasCredentials() {
		return ADLStatus{Reason: "no signed Binance credentials"}
	}
	adlState.mu.Lock()
	if !adlState.at.IsZero() && time.Since(adlState.at) < adlCacheTTL {
		st := adlState.last
		adlState.mu.Unlock()
		return st
	}
	adlState.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, adlFetchTimeout)
	defer cancel()
	rows, err := s.rt.Execution.Client.ADLQuantile(cctx, "")
	st := adlFromRows(rows, err)
	adlState.mu.Lock()
	adlState.last, adlState.at = st, time.Now()
	adlState.mu.Unlock()
	return st
}

func adlFromRows(rows []binanceex.ADLQuantileRow, err error) ADLStatus {
	if err != nil {
		return ADLStatus{Reason: "adlQuantile unavailable: " + err.Error(), FetchedAt: time.Now().UTC()}
	}
	st := ADLStatus{Available: true, Quantiles: map[string]map[string]int{}, FetchedAt: time.Now().UTC()}
	var hot []string
	for _, r := range rows {
		st.Quantiles[r.Symbol] = r.ADLQuantile
		for side, q := range r.ADLQuantile {
			if side == "HEDGE" {
				continue
			}
			if q > st.MaxQuant {
				st.MaxQuant = q
			}
			if q >= adlWarnQuantile {
				hot = append(hot, r.Symbol+":"+side)
			}
		}
	}
	if len(hot) > 0 {
		sort.Strings(hot)
		st.Warning = "high auto-deleveraging queue position (quantile >= 3): "
		for i, h := range hot {
			if i > 0 {
				st.Warning += ", "
			}
			st.Warning += h
		}
	}
	return st
}
