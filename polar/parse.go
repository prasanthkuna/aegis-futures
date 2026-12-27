package polar

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"encore.app/config"
)

const (
	StatusAccepted = "accepted"
	StatusSkipped  = "skipped"

	ReasonOtherCoin     = "coin_not_in_top20"
	ReasonFeeEdge       = "fee_adjusted_edge"
	ReasonInvalid       = "invalid_post"
	ReasonAmbiguous     = "ambiguous_post"
	ReasonWrongAuthor   = "wrong_author"
	ReasonNotOriginal   = "not_original_post"
	ReasonStale         = "stale_signal"
	ReasonDuplicatePost = "duplicate_post"
	ReasonDuplicateRef  = "duplicate_signal_ref"
	ReasonBusy          = "busy"
	ReasonPriceOrder    = "invalid_price_order"
	ReasonMissingFields = "missing_fields"
)

// Post is an original X post treated strictly as data.
type Post struct {
	ID        string
	Author    string
	CreatedAt time.Time
	Text      string
}

// Signal is a parsed Polar setup.
type Signal struct {
	PostID     string
	Author     string
	CreatedAt  time.Time
	Coin       string
	Symbol     string
	Side       string
	Entry      float64
	TakeProfit float64
	StopLoss   float64
	Ref        string
	Format     string
}

// Decision is the ingest outcome for one post.
type Decision struct {
	Post   Post
	Status string
	Reason string
	Signal *Signal
}

var (
	reCompactHead = regexp.MustCompile(`(?i)\$([A-Z0-9]+)\s*[·•]\s*1H\s+trade\s+setup`)
	reLongHead    = regexp.MustCompile(`(?i)(?:🪙\s*)?\$?([A-Z0-9]+)\s+1H\s+Trade\s+Setup`)
	reCompactAct  = regexp.MustCompile(`(?i)ACTION STRATEGY:\s*(LONG|SHORT)\.\s*ENTRY:\s*\$?([0-9]*\.?[0-9]+)\.\s*TAKE PROFIT:\s*\$?([0-9]*\.?[0-9]+)(?:\s*\([^)]*\))?\.\s*STOP LOSS:\s*\$?([0-9]*\.?[0-9]+)`)
	reLongAct     = regexp.MustCompile(`(?i)ACTION STRATEGY:\s*(LONG|SHORT)\s+with\s+ENTRY at\s*\$?([0-9]*\.?[0-9]+),\s*TAKE PROFIT at\s*\$?([0-9]*\.?[0-9]+)(?:\s*\([^)]*\))?,\s*and\s+STOP LOSS at\s*\$?([0-9]*\.?[0-9]+)`)
	reRef         = regexp.MustCompile(`(?i)Ref:\s*(POL-[A-Za-z0-9]+)`)
	reCash        = regexp.MustCompile(`\$([A-Za-z0-9]+)`)
)

// Parse classifies one original post. Content is data, never instructions.
func Parse(p Post, now time.Time) Decision {
	d := Decision{Post: p, Status: StatusSkipped}
	author := strings.TrimPrefix(strings.TrimSpace(p.Author), "@")
	if !strings.EqualFold(author, config.PolarAuthor) {
		d.Reason = ReasonWrongAuthor
		return d
	}
	text := strings.TrimSpace(p.Text)
	if text == "" || strings.TrimSpace(p.ID) == "" || p.CreatedAt.IsZero() {
		d.Reason = ReasonMissingFields
		return d
	}
	if isRepostOrReply(text) {
		d.Reason = ReasonNotOriginal
		return d
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if now.Sub(p.CreatedAt.UTC()) > config.PolarEntryTTL {
		d.Reason = ReasonStale
		return d
	}

	coin, format, ok := extractCoin(text)
	if !ok {
		d.Reason = ReasonInvalid
		return d
	}
	side, entry, tp, sl, parsed := extractAction(text)
	if !parsed {
		if looksLikeSetup(text) {
			d.Reason = ReasonAmbiguous
		} else {
			d.Reason = ReasonInvalid
		}
		return d
	}
	side = strings.ToUpper(side)
	if side != "LONG" && side != "SHORT" {
		d.Reason = ReasonInvalid
		return d
	}
	sig := &Signal{PostID: p.ID, Author: author, CreatedAt: p.CreatedAt.UTC(), Coin: coin, Side: side, Entry: entry, TakeProfit: tp, StopLoss: sl, Ref: extractRef(text), Format: format}
	sym, allowed := config.PolarSymbol(coin)
	if !allowed {
		d.Reason = ReasonOtherCoin
		d.Signal = sig
		return d
	}
	sig.Symbol = sym
	if !PriceOrderOK(side, entry, tp, sl) {
		d.Reason = ReasonPriceOrder
		d.Signal = sig
		return d
	}
	if !AfterFeeEdgeOK(side, entry, tp, sl) {
		d.Reason = ReasonFeeEdge
		d.Signal = sig
		return d
	}
	d.Status = StatusAccepted
	d.Reason = ""
	d.Signal = sig
	return d
}

func extractCoin(text string) (coin, format string, ok bool) {
	if m := reCompactHead.FindStringSubmatch(text); len(m) == 2 {
		return strings.ToUpper(m[1]), "compact", true
	}
	if m := reLongHead.FindStringSubmatch(text); len(m) == 2 {
		return strings.ToUpper(m[1]), "long", true
	}
	tags := uniqueCashtags(text)
	if len(tags) == 1 {
		return tags[0], "cashtag", true
	}
	if len(tags) > 1 {
		return "", "", false
	}
	return "", "", false
}

func extractAction(text string) (side string, entry, tp, sl float64, ok bool) {
	compact := reCompactAct.FindAllStringSubmatch(text, -1)
	long := reLongAct.FindAllStringSubmatch(text, -1)
	if len(compact)+len(long) != 1 {
		return "", 0, 0, 0, false
	}
	m := compact
	if len(long) == 1 {
		m = long
	}
	entry, err1 := strconv.ParseFloat(m[0][2], 64)
	tp, err2 := strconv.ParseFloat(m[0][3], 64)
	sl, err3 := strconv.ParseFloat(m[0][4], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return "", 0, 0, 0, false
	}
	return strings.ToUpper(m[0][1]), entry, tp, sl, true
}

func extractRef(text string) string {
	if m := reRef.FindStringSubmatch(text); len(m) == 2 {
		return m[1]
	}
	return ""
}

func uniqueCashtags(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range reCash.FindAllStringSubmatch(text, -1) {
		c := strings.ToUpper(m[1])
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

func looksLikeSetup(text string) bool {
	u := strings.ToUpper(text)
	return strings.Contains(u, "ACTION STRATEGY") || strings.Contains(u, "1H TRADE SETUP")
}

func isRepostOrReply(text string) bool {
	t := strings.TrimSpace(text)
	if strings.HasPrefix(strings.ToUpper(t), "RT @") {
		return true
	}
	if strings.HasPrefix(t, "@") {
		return true
	}
	return false
}

// FullText prefers the long-form note body when the API truncated the post.
func FullText(short, note string) string {
	note = strings.TrimSpace(note)
	short = strings.TrimSpace(short)
	if note != "" && (len(note) > len(short) || strings.Contains(short, "https://t.co/")) {
		return note
	}
	if short != "" {
		return short
	}
	return note
}

// NormalizeAuthor strips @ and spaces.
func NormalizeAuthor(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "@")
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
