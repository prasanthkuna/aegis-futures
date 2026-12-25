package binanceex

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type AggTrade struct {
	Symbol    string
	Price     float64
	Quantity  float64
	IsBuyer   bool
	EventTime time.Time
}

type BookTicker struct {
	Symbol   string
	BidPrice float64
	AskPrice float64
	BidQty   float64
	AskQty   float64
}

type Kline struct {
	Symbol    string
	Interval  string
	Open      float64
	High      float64
	Low       float64
	Close     float64
	Volume    float64
	Closed    bool
	OpenTime  time.Time
	CloseTime time.Time
}

type WSCallbacks struct {
	OnAggTrade   func(AggTrade)
	OnBookTicker func(BookTicker)
	OnKline      func(Kline)
}

type WSManager struct {
	net       Network
	callbacks WSCallbacks
	mu        sync.Mutex
	conns     []*websocket.Conn
	cancel    context.CancelFunc
}

func NewWSManager(net Network, cb WSCallbacks) *WSManager {
	return &WSManager{net: net, callbacks: cb}
}

// ReplaceStreams closes existing connections and subscribes to the given symbols.
func (m *WSManager) ReplaceStreams(parent context.Context, symbols []string) {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	for _, c := range m.conns {
		_ = c.Close()
	}
	m.conns = nil
	m.mu.Unlock()

	if len(symbols) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.cancel = cancel
	m.mu.Unlock()
	m.Start(ctx, symbols)
}

func (m *WSManager) Start(ctx context.Context, symbols []string) {
	if len(symbols) == 0 {
		return
	}
	publicStreams := make([]string, 0, len(symbols))
	marketStreams := make([]string, 0, len(symbols)*2)
	for _, s := range symbols {
		low := strings.ToLower(s)
		publicStreams = append(publicStreams, low+"@bookTicker")
		marketStreams = append(marketStreams, low+"@aggTrade", low+"@kline_5m")
	}
	// Binance combined stream limit — batch by 30 streams.
	const batch = 30
	spawn := func(streams []string, market bool) {
		for i := 0; i < len(streams); i += batch {
			end := i + batch
			if end > len(streams) {
				end = len(streams)
			}
			batchStreams := streams[i:end]
			go m.runCombined(ctx, batchStreams, market)
		}
	}
	spawn(publicStreams, false)
	spawn(marketStreams, true)
}

func (m *WSManager) runCombined(ctx context.Context, streams []string, market bool) {
	url := m.net.PublicStreamURL(streams)
	if market {
		url = m.net.MarketStreamURL(streams)
	}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			log.Printf("binance ws dial: %v", err)
			time.Sleep(3 * time.Second)
			continue
		}
		m.mu.Lock()
		m.conns = append(m.conns, conn)
		m.mu.Unlock()

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				conn.Close()
				break
			}
			m.dispatch(msg)
		}
		time.Sleep(2 * time.Second)
	}
}

func (m *WSManager) dispatch(msg []byte) {
	var envelope struct {
		Stream string          `json:"stream"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(msg, &envelope); err != nil {
		return
	}
	stream := envelope.Stream
	raw := envelope.Data
	if strings.Contains(stream, "@aggTrade") {
		var e struct {
			S string `json:"s"`
			P string `json:"p"`
			Q string `json:"q"`
			M bool   `json:"m"`
			T int64  `json:"T"`
		}
		if json.Unmarshal(raw, &e) == nil && m.callbacks.OnAggTrade != nil {
			m.callbacks.OnAggTrade(AggTrade{
				Symbol: e.S, Price: ParseFloat(e.P), Quantity: ParseFloat(e.Q),
				IsBuyer: !e.M, EventTime: time.UnixMilli(e.T),
			})
		}
		return
	}
	if strings.Contains(stream, "@bookTicker") {
		var e struct {
			S  string `json:"s"`
			B  string `json:"b"`
			A  string `json:"a"`
			Bq string `json:"B"`
			Aq string `json:"A"`
		}
		if json.Unmarshal(raw, &e) == nil && m.callbacks.OnBookTicker != nil {
			m.callbacks.OnBookTicker(BookTicker{
				Symbol: e.S, BidPrice: ParseFloat(e.B), AskPrice: ParseFloat(e.A),
				BidQty: ParseFloat(e.Bq), AskQty: ParseFloat(e.Aq),
			})
		}
		return
	}
	if strings.Contains(stream, "@kline_5m") {
		var e struct {
			S string `json:"s"`
			K struct {
				OpenTime  int64  `json:"t"`
				CloseTime int64  `json:"T"`
				O         string `json:"o"`
				H         string `json:"h"`
				L         string `json:"l"`
				C         string `json:"c"`
				V         string `json:"v"`
				X         bool   `json:"x"`
			} `json:"k"`
		}
		if json.Unmarshal(raw, &e) == nil && m.callbacks.OnKline != nil {
			m.callbacks.OnKline(Kline{
				Symbol: e.S, Interval: "5m",
				Open: ParseFloat(e.K.O), High: ParseFloat(e.K.H),
				Low: ParseFloat(e.K.L), Close: ParseFloat(e.K.C),
				Volume: ParseFloat(e.K.V), Closed: e.K.X,
				OpenTime:  time.UnixMilli(e.K.OpenTime),
				CloseTime: time.UnixMilli(e.K.CloseTime),
			})
		}
	}
}

func (m *WSManager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	for _, c := range m.conns {
		_ = c.Close()
	}
	m.conns = nil
}
