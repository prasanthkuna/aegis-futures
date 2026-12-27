package binanceex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"encore.app/config"
)

type Client struct {
	key        string
	secret     string
	net        Network
	httpClient *http.Client
	Filters    *FilterCache
	limiter    *ipLimiter
	cache      *readCache

	bucketsMu    sync.Mutex
	bucketsAt    time.Time
	buckets      AccountBuckets
	bucketsStart int64
}

func NewClient(key, secret string, testnet bool) *Client {
	return NewClientWithNetwork(key, secret, ResolveNetwork(context.Background(), testnet))
}

func NewClientWithNetwork(key, secret string, net Network) *Client {
	return &Client{
		key:    key,
		secret: secret,
		net:    net,
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConns:          32,
				MaxIdleConnsPerHost:   8,
				IdleConnTimeout:       30 * time.Second,
				ResponseHeaderTimeout: 8 * time.Second,
			},
		},
		Filters: NewFilterCache(),
		limiter: limiterFor(net.RESTBase),
		cache:   newReadCache(),
	}
}

func (c *Client) Network() Network {
	if c == nil {
		return Network{}
	}
	return c.net
}

// HTTPClient returns the REST client used for signed and public calls.
func (c *Client) HTTPClient() *http.Client {
	if c == nil {
		return nil
	}
	return c.httpClient
}

// SetHTTPClient replaces the REST client. Integration tests use this to wrap
// the real Demo transport without substituting a mock exchange.
func (c *Client) SetHTTPClient(h *http.Client) {
	if c == nil || h == nil {
		return
	}
	c.httpClient = h
}

func (c *Client) HasCredentials() bool {
	return c != nil && strings.TrimSpace(c.key) != "" && strings.TrimSpace(c.secret) != ""
}

type Ticker24hr struct {
	Symbol      string `json:"symbol"`
	LastPrice   string `json:"lastPrice"`
	QuoteVolume string `json:"quoteVolume"`
}

type ExchangeFilter struct {
	FilterType  string `json:"filterType"`
	StepSize    string `json:"stepSize"`
	MinQty      string `json:"minQty"`
	MaxQty      string `json:"maxQty"`
	TickSize    string `json:"tickSize"`
	Notional    string `json:"notional"`
	MinNotional string `json:"minNotional"`
}

type ExchangeSymbol struct {
	Symbol            string           `json:"symbol"`
	Status            string           `json:"status"`
	ContractType      string           `json:"contractType"`
	QuoteAsset        string           `json:"quoteAsset"`
	PricePrecision    int              `json:"pricePrecision"`
	QuantityPrecision int              `json:"quantityPrecision"`
	Filters           []ExchangeFilter `json:"filters"`
}

type ExchangeInfo struct {
	Symbols []ExchangeSymbol `json:"symbols"`
}

type AccountBalance struct {
	TotalWalletBalance    string `json:"totalWalletBalance"`
	AvailableBalance      string `json:"availableBalance"`
	TotalUnrealizedProfit string `json:"totalUnrealizedProfit"`
	TotalMarginBalance    string `json:"totalMarginBalance"`
	MaxWithdrawAmount     string `json:"maxWithdrawAmount"`
}

type CommissionRate struct {
	Symbol              string `json:"symbol"`
	MakerCommissionRate string `json:"makerCommissionRate"`
	TakerCommissionRate string `json:"takerCommissionRate"`
}

type FundingRate struct {
	Symbol      string `json:"symbol"`
	FundingRate string `json:"fundingRate"`
	FundingTime int64  `json:"fundingTime"`
	MarkPrice   string `json:"markPrice"`
}

// AccountBuckets keeps exchange reconciliation fields distinct.
type AccountBuckets struct {
	WalletBalance   float64
	AvailableMargin float64
	UnrealizedPnL   float64
	MarginBalance   float64
	RealizedPnL     float64
	Commission      float64
	Funding         float64
	Transfers       float64

	EarlierRealizedPnL      float64
	EarlierCommission       float64
	EarlierFunding          float64
	StrategyRealizedPnL     float64
	StrategyCommission      float64
	StrategyFunding         float64
	StrategyFundingBySymbol map[string]float64
	StrategySymbols         []string
}

type PositionRisk struct {
	Symbol           string `json:"symbol"`
	PositionAmt      string `json:"positionAmt"`
	EntryPrice       string `json:"entryPrice"`
	MarkPrice        string `json:"markPrice"`
	UnRealizedProfit string `json:"unRealizedProfit"`
	LiquidationPrice string `json:"liquidationPrice"`
	Leverage         string `json:"leverage"`
	MarginType       string `json:"marginType"`
	Isolated         bool   `json:"isolated"`
}

type OrderResponse struct {
	OrderID       int64  `json:"orderId"`
	ClientOrderID string `json:"clientOrderId"`
	Symbol        string `json:"symbol"`
	Status        string `json:"status"`
	AvgPrice      string `json:"avgPrice"`
	ExecutedQty   string `json:"executedQty"`
	OrigQty       string `json:"origQty"`
	Price         string `json:"price"`
	StopPrice     string `json:"stopPrice"`
	Type          string `json:"type"`
	Side          string `json:"side"`
	ReduceOnly    bool   `json:"reduceOnly"`
	ClosePosition bool   `json:"closePosition"`
}

type BookTickerREST struct {
	Symbol   string `json:"symbol"`
	BidPrice string `json:"bidPrice"`
	AskPrice string `json:"askPrice"`
}

type UserTrade struct {
	ID              int64  `json:"id"`
	OrderID         int64  `json:"orderId"`
	Symbol          string `json:"symbol"`
	Price           string `json:"price"`
	Qty             string `json:"qty"`
	Commission      string `json:"commission"`
	CommissionAsset string `json:"commissionAsset"`
	RealizedPnl     string `json:"realizedPnl"`
	Side            string `json:"side"`
	Time            int64  `json:"time"`
}

func (c *Client) signedParams(params url.Values) url.Values {
	if params == nil {
		params = url.Values{}
	}
	params.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	params.Set("recvWindow", "5000")
	return params
}

func (c *Client) do(ctx context.Context, method, path string, signed bool, params url.Values) ([]byte, error) {
	if c.cache == nil {
		c.cache = newReadCache()
	}
	if c.limiter == nil {
		c.limiter = limiterFor(c.net.RESTBase)
	}
	cacheKey := ""
	if method == http.MethodGet && signed && cacheableSignedGET(path) {
		cacheKey = path + "?" + CanonicalQuery(params)
		return c.cache.do(ctx, cacheKey, func() ([]byte, error) {
			// Finish the exchange read even if the first waiter times out, so a
			// short dashboard deadline cannot cancel a shared guardian fetch.
			fctx, cancel := context.WithTimeout(context.Background(), defaultReadWait)
			defer cancel()
			body, err := c.doOnce(fctx, method, path, signed, params)
			return body, RedactError(err)
		})
	}
	body, err := c.doOnce(ctx, method, path, signed, params)
	if err == nil && method != http.MethodGet {
		c.cache.invalidate()
		c.invalidateBuckets()
	}
	return body, RedactError(err)
}

func (c *Client) doOnce(ctx context.Context, method, path string, signed bool, params url.Values) ([]byte, error) {
	if params == nil {
		params = url.Values{}
	} else {
		clone := url.Values{}
		for k, vs := range params {
			clone[k] = append([]string(nil), vs...)
		}
		params = clone
	}
	timeout := defaultReadWait
	if method != http.MethodGet {
		timeout = 10 * time.Second
	}
	ctx, cancel := withDefaultTimeout(ctx, timeout)
	defer cancel()
	if err := c.limiter.wait(ctx); err != nil {
		return nil, err
	}
	u := c.net.RESTBase + path
	if signed {
		params = c.signedParams(params)
		u += "?" + SignedQuery(c.secret, params)
	} else if len(params) > 0 {
		u += "?" + CanonicalQuery(params)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	if (signed || c.key != "") && c.key != "" {
		req.Header.Set("X-MBX-APIKEY", c.key)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, RedactError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		apiErr := classifyHTTPError(method, path, resp.StatusCode, string(body))
		if e, ok := apiErr.(*APIError); ok {
			e.RetryAfter = parseRetryAfter(resp.Header)
			if e.RateLimited || e.IPBanned {
				c.limiter.noteRateLimit(e.RetryAfter, e.IPBanned)
			}
		}
		return nil, apiErr
	}
	c.limiter.noteSuccess()
	return body, nil
}

// RateLimitedUntil is the shared IP backoff deadline after 429/418.
func (c *Client) RateLimitedUntil() time.Time {
	if c == nil || c.limiter == nil {
		return time.Time{}
	}
	return c.limiter.BackoffUntil()
}

func (c *Client) Get(ctx context.Context, path string, signed bool, params url.Values) ([]byte, error) {
	return c.do(ctx, http.MethodGet, path, signed, params)
}

func (c *Client) Post(ctx context.Context, path string, params url.Values) ([]byte, error) {
	return c.do(ctx, http.MethodPost, path, true, params)
}

func (c *Client) Delete(ctx context.Context, path string, params url.Values) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, path, true, params)
}

func (c *Client) Ticker24hrAll(ctx context.Context) ([]Ticker24hr, error) {
	body, err := c.Get(ctx, "/fapi/v1/ticker/24hr", false, nil)
	if err != nil {
		return nil, err
	}
	var out []Ticker24hr
	return out, json.Unmarshal(body, &out)
}

func (c *Client) ExchangeInfo(ctx context.Context) (*ExchangeInfo, error) {
	body, err := c.Get(ctx, "/fapi/v1/exchangeInfo", false, nil)
	if err != nil {
		return nil, err
	}
	var out ExchangeInfo
	return &out, json.Unmarshal(body, &out)
}

func (c *Client) BookTicker(ctx context.Context, symbol string) (*BookTickerREST, error) {
	p := url.Values{}
	p.Set("symbol", symbol)
	body, err := c.Get(ctx, "/fapi/v1/ticker/bookTicker", false, p)
	if err != nil {
		return nil, err
	}
	var out BookTickerREST
	return &out, json.Unmarshal(body, &out)
}

func (c *Client) Account(ctx context.Context) (*AccountBalance, error) {
	body, err := c.Get(ctx, "/fapi/v2/account", true, nil)
	if err != nil {
		return nil, err
	}
	var raw AccountBalance
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	return &raw, nil
}

func (c *Client) CommissionRate(ctx context.Context, symbol string) (*CommissionRate, error) {
	if c == nil || !c.HasCredentials() {
		return nil, fmt.Errorf("binance credentials unavailable for commissionRate")
	}
	p := url.Values{}
	p.Set("symbol", symbol)
	body, err := c.Get(ctx, "/fapi/v1/commissionRate", true, p)
	if err != nil {
		return nil, err
	}
	var out CommissionRate
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if ParseFloat(out.TakerCommissionRate) <= 0 {
		return nil, fmt.Errorf("commissionRate missing taker rate for %s", symbol)
	}
	return &out, nil
}

// ADLQuantileRow is one symbol's auto-deleveraging queue estimate (0 lowest .. 4 highest).
type ADLQuantileRow struct {
	Symbol      string         `json:"symbol"`
	ADLQuantile map[string]int `json:"adlQuantile"`
}

// ADLQuantile reads /fapi/v1/adlQuantile (signed, USER_DATA). Empty symbol returns all positions.
func (c *Client) ADLQuantile(ctx context.Context, symbol string) ([]ADLQuantileRow, error) {
	if c == nil || !c.HasCredentials() {
		return nil, fmt.Errorf("binance credentials unavailable for adlQuantile")
	}
	p := url.Values{}
	if symbol != "" {
		p.Set("symbol", symbol)
	}
	body, err := c.Get(ctx, "/fapi/v1/adlQuantile", true, p)
	if err != nil {
		return nil, err
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '{' {
		var one ADLQuantileRow
		if err := json.Unmarshal(body, &one); err != nil {
			return nil, err
		}
		return []ADLQuantileRow{one}, nil
	}
	var out []ADLQuantileRow
	return out, json.Unmarshal(body, &out)
}

func (c *Client) FundingRates(ctx context.Context, symbol string, startTimeMs, endTimeMs int64) ([]FundingRate, error) {
	p := url.Values{}
	if symbol != "" {
		p.Set("symbol", symbol)
	}
	if startTimeMs > 0 {
		p.Set("startTime", strconv.FormatInt(startTimeMs, 10))
	}
	if endTimeMs > 0 {
		p.Set("endTime", strconv.FormatInt(endTimeMs, 10))
	}
	p.Set("limit", "1000")
	body, err := c.Get(ctx, "/fapi/v1/fundingRate", false, p)
	if err != nil {
		return nil, err
	}
	var out []FundingRate
	return out, json.Unmarshal(body, &out)
}

func (c *Client) PositionRisk(ctx context.Context, symbol string) ([]PositionRisk, error) {
	p := url.Values{}
	if symbol != "" {
		p.Set("symbol", symbol)
	}
	body, err := c.Get(ctx, "/fapi/v2/positionRisk", true, p)
	if err != nil {
		return nil, err
	}
	var out []PositionRisk
	return out, json.Unmarshal(body, &out)
}

func (c *Client) PlaceOrder(ctx context.Context, p url.Values) (*OrderResponse, error) {
	body, err := c.Post(ctx, "/fapi/v1/order", p)
	if err != nil {
		return nil, err
	}
	var out OrderResponse
	return &out, json.Unmarshal(body, &out)
}

func (c *Client) GetOrder(ctx context.Context, symbol, origClientOrderID string, orderID int64) (*OrderResponse, error) {
	p := url.Values{}
	p.Set("symbol", symbol)
	if origClientOrderID != "" {
		p.Set("origClientOrderId", origClientOrderID)
	}
	if orderID > 0 {
		p.Set("orderId", strconv.FormatInt(orderID, 10))
	}
	body, err := c.Get(ctx, "/fapi/v1/order", true, p)
	if err != nil {
		return nil, err
	}
	var out OrderResponse
	return &out, json.Unmarshal(body, &out)
}

func (c *Client) OpenOrders(ctx context.Context, symbol string) ([]OrderResponse, error) {
	p := url.Values{}
	if symbol != "" {
		p.Set("symbol", symbol)
	}
	body, err := c.Get(ctx, "/fapi/v1/openOrders", true, p)
	if err != nil {
		return nil, err
	}
	var out []OrderResponse
	return out, json.Unmarshal(body, &out)
}

func (c *Client) CancelOrder(ctx context.Context, symbol string, orderID int64) error {
	p := url.Values{}
	p.Set("symbol", symbol)
	p.Set("orderId", strconv.FormatInt(orderID, 10))
	_, err := c.Delete(ctx, "/fapi/v1/order", p)
	return err
}

func (c *Client) CancelOrderByClientID(ctx context.Context, symbol, clientOrderID string) error {
	p := url.Values{}
	p.Set("symbol", symbol)
	p.Set("origClientOrderId", clientOrderID)
	_, err := c.Delete(ctx, "/fapi/v1/order", p)
	return err
}

func (c *Client) CancelAllOpenOrders(ctx context.Context, symbol string) error {
	p := url.Values{}
	p.Set("symbol", symbol)
	_, err := c.Delete(ctx, "/fapi/v1/allOpenOrders", p)
	return err
}

func (c *Client) SetLeverage(ctx context.Context, symbol string, lev int) error {
	p := url.Values{}
	p.Set("symbol", symbol)
	p.Set("leverage", strconv.Itoa(lev))
	_, err := c.Post(ctx, "/fapi/v1/leverage", p)
	return err
}

func (c *Client) SetMarginType(ctx context.Context, symbol, marginType string) error {
	p := url.Values{}
	p.Set("symbol", symbol)
	p.Set("marginType", marginType)
	_, err := c.Post(ctx, "/fapi/v1/marginType", p)
	if IsNoNeedMarginChange(err) {
		return nil
	}
	return err
}

func (c *Client) UserTrades(ctx context.Context, symbol string, orderID int64) ([]UserTrade, error) {
	return c.UserTradesSince(ctx, symbol, orderID, 0)
}

func (c *Client) UserTradesSince(ctx context.Context, symbol string, orderID, startTimeMs int64) ([]UserTrade, error) {
	var all []UserTrade
	start := startTimeMs
	for page := 0; page < 20; page++ {
		p := url.Values{}
		p.Set("symbol", symbol)
		if orderID > 0 {
			p.Set("orderId", strconv.FormatInt(orderID, 10))
		}
		if start > 0 {
			p.Set("startTime", strconv.FormatInt(start, 10))
		}
		p.Set("limit", "1000")
		body, err := c.Get(ctx, "/fapi/v1/userTrades", true, p)
		if err != nil {
			return nil, err
		}
		var rows []UserTrade
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if orderID > 0 || len(rows) < 1000 {
			return all, nil
		}
		last := rows[len(rows)-1].Time
		if last <= start {
			return nil, fmt.Errorf("userTrades pagination stalled at %d", last)
		}
		start = last + 1
	}
	return nil, fmt.Errorf("userTrades window exceeded pagination cap")
}

// AllOrdersSince returns recent USDⓈ-M orders for symbol, including filled,
// canceled, and expired orders. Used to match UNKNOWN client IDs to fills.
func (c *Client) AllOrdersSince(ctx context.Context, symbol string, startTimeMs int64) ([]OrderResponse, error) {
	p := url.Values{}
	p.Set("symbol", symbol)
	if startTimeMs > 0 {
		p.Set("startTime", strconv.FormatInt(startTimeMs, 10))
	}
	p.Set("limit", "1000")
	body, err := c.Get(ctx, "/fapi/v1/allOrders", true, p)
	if err != nil {
		return nil, err
	}
	var out []OrderResponse
	return out, json.Unmarshal(body, &out)
}

type IncomeRecord struct {
	Symbol     string `json:"symbol"`
	IncomeType string `json:"incomeType"`
	Income     string `json:"income"`
	Asset      string `json:"asset"`
	Time       int64  `json:"time"`
	TranID     int64  `json:"tranId"`
	TradeID    string `json:"tradeId"`
}

func (c *Client) Income(ctx context.Context, symbol, incomeType string, startTimeMs int64) ([]IncomeRecord, error) {
	return c.IncomeWindow(ctx, symbol, incomeType, startTimeMs, 0)
}

// IncomeAll pages /fapi/v1/income until the window is complete.
func (c *Client) IncomeAll(ctx context.Context, symbol, incomeType string, startTimeMs, endTimeMs int64) ([]IncomeRecord, error) {
	var all []IncomeRecord
	start := startTimeMs
	for page := 0; page < 50; page++ {
		rows, err := c.IncomeWindow(ctx, symbol, incomeType, start, endTimeMs)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < 1000 {
			return all, nil
		}
		last := rows[len(rows)-1].Time
		if last <= start {
			return nil, fmt.Errorf("income pagination stalled at %d", last)
		}
		start = last + 1
	}
	return nil, fmt.Errorf("income window exceeded pagination cap")
}

func (c *Client) IncomeWindow(ctx context.Context, symbol, incomeType string, startTimeMs, endTimeMs int64) ([]IncomeRecord, error) {
	p := url.Values{}
	if symbol != "" {
		p.Set("symbol", symbol)
	}
	if incomeType != "" {
		p.Set("incomeType", incomeType)
	}
	if startTimeMs > 0 {
		p.Set("startTime", strconv.FormatInt(startTimeMs, 10))
	}
	if endTimeMs > 0 {
		p.Set("endTime", strconv.FormatInt(endTimeMs, 10))
	}
	p.Set("limit", "1000")
	body, err := c.Get(ctx, "/fapi/v1/income", true, p)
	if err != nil {
		return nil, err
	}
	var out []IncomeRecord
	return out, json.Unmarshal(body, &out)
}

const accountBucketsTTL = 10 * time.Second

func (c *Client) invalidateBuckets() {
	if c == nil {
		return
	}
	c.bucketsMu.Lock()
	c.bucketsAt = time.Time{}
	c.bucketsMu.Unlock()
}

// LoadAccountBuckets reads wallet, margin, unrealized PnL, and income buckets
// as distinct exchange fields. It never collapses them into ending balance.
func (c *Client) LoadAccountBuckets(ctx context.Context, startTimeMs int64) (AccountBuckets, error) {
	if c != nil {
		c.bucketsMu.Lock()
		if !c.bucketsAt.IsZero() && time.Since(c.bucketsAt) < accountBucketsTTL && c.bucketsStart == startTimeMs {
			out := cloneAccountBuckets(c.buckets)
			c.bucketsMu.Unlock()
			return out, nil
		}
		// Dashboard polls pass a moving 30-day start. Reuse a fresh snapshot
		// instead of paging /income on every guardian-adjacent read.
		if !c.bucketsAt.IsZero() && time.Since(c.bucketsAt) < accountBucketsTTL && startTimeMs > 0 && c.bucketsStart > 0 && abs64(startTimeMs-c.bucketsStart) < 15_000 {
			out := cloneAccountBuckets(c.buckets)
			c.bucketsMu.Unlock()
			return out, nil
		}
		c.bucketsMu.Unlock()
	}
	var out AccountBuckets
	acct, err := c.Account(ctx)
	if err != nil {
		return out, err
	}
	for _, f := range []struct {
		raw  string
		dest *float64
	}{{acct.TotalWalletBalance, &out.WalletBalance}, {acct.AvailableBalance, &out.AvailableMargin}, {acct.TotalUnrealizedProfit, &out.UnrealizedPnL}, {acct.TotalMarginBalance, &out.MarginBalance}} {
		v, err := strconv.ParseFloat(strings.TrimSpace(f.raw), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return AccountBuckets{}, fmt.Errorf("invalid account numeric field")
		}
		*f.dest = v
	}
	rows, err := c.IncomeAll(ctx, "", "", startTimeMs, 0)
	if err != nil {
		return out, err
	}
	cutoff := config.DemoProvenFillStart.UnixMilli()
	splitDemo := c != nil && c.net.Testnet
	seenSymbols := map[string]bool{}
	if splitDemo {
		out.StrategyFundingBySymbol = map[string]float64{}
	}
	for _, rec := range rows {
		v, err := strconv.ParseFloat(strings.TrimSpace(rec.Income), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return AccountBuckets{}, fmt.Errorf("invalid income amount")
		}
		earlier := splitDemo && rec.Time > 0 && rec.Time < cutoff
		switch rec.IncomeType {
		case "REALIZED_PNL":
			out.RealizedPnL += v
			if earlier {
				out.EarlierRealizedPnL += v
			} else {
				out.StrategyRealizedPnL += v
			}
		case "COMMISSION":
			out.Commission += v
			if earlier {
				out.EarlierCommission += v
			} else {
				out.StrategyCommission += v
			}
		case "FUNDING_FEE":
			out.Funding += v
			if earlier {
				out.EarlierFunding += v
			} else {
				out.StrategyFunding += v
				if splitDemo && rec.Symbol != "" {
					out.StrategyFundingBySymbol[rec.Symbol] += v
				}
			}
		case "TRANSFER":
			out.Transfers += v
		}
		if splitDemo && !earlier && rec.Symbol != "" && !seenSymbols[rec.Symbol] {
			seenSymbols[rec.Symbol] = true
			out.StrategySymbols = append(out.StrategySymbols, rec.Symbol)
		}
	}
	if !splitDemo {
		out.StrategyRealizedPnL = out.RealizedPnL
		out.StrategyCommission = out.Commission
		out.StrategyFunding = out.Funding
	}
	if c != nil {
		c.bucketsMu.Lock()
		c.buckets = cloneAccountBuckets(out)
		c.bucketsAt = time.Now()
		c.bucketsStart = startTimeMs
		c.bucketsMu.Unlock()
	}
	return out, nil
}

func cloneAccountBuckets(in AccountBuckets) AccountBuckets {
	out := in
	if in.StrategyFundingBySymbol != nil {
		out.StrategyFundingBySymbol = make(map[string]float64, len(in.StrategyFundingBySymbol))
		for k, v := range in.StrategyFundingBySymbol {
			out.StrategyFundingBySymbol[k] = v
		}
	}
	if in.StrategySymbols != nil {
		out.StrategySymbols = append([]string(nil), in.StrategySymbols...)
	}
	return out
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func ParseFloat(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

func FormatQty(q float64, precision int) string {
	format := "%." + strconv.Itoa(precision) + "f"
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf(format, q), "0"), ".")
}

// EnsureIsolatedAndLeverage sets ISOLATED + leverage<=5 and verifies via positionRisk.
func (c *Client) EnsureIsolatedAndLeverage(ctx context.Context, symbol string, leverage int) error {
	if c == nil {
		return fmt.Errorf("nil binance client")
	}
	if leverage > 5 {
		return fmt.Errorf("leverage %d exceeds hard cap 5", leverage)
	}
	if leverage < 1 {
		leverage = 1
	}
	if err := c.SetMarginType(ctx, symbol, "ISOLATED"); err != nil {
		return fmt.Errorf("set margin type: %w", err)
	}
	if err := c.SetLeverage(ctx, symbol, leverage); err != nil {
		return fmt.Errorf("set leverage: %w", err)
	}
	risks, err := c.PositionRisk(ctx, symbol)
	if err != nil {
		return fmt.Errorf("positionRisk verify: %w", err)
	}
	var found *PositionRisk
	for i := range risks {
		if risks[i].Symbol == symbol {
			found = &risks[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("positionRisk missing %s", symbol)
	}
	mt := strings.ToLower(strings.TrimSpace(found.MarginType))
	if mt == "" && found.Isolated {
		mt = "isolated"
	}
	if mt != "isolated" {
		return fmt.Errorf("%s marginType=%q want isolated", symbol, found.MarginType)
	}
	lev, _ := strconv.Atoi(found.Leverage)
	if lev <= 0 || lev > 5 {
		return fmt.Errorf("%s leverage=%s want <=5", symbol, found.Leverage)
	}
	return nil
}
