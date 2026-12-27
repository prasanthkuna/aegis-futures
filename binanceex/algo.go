package binanceex

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// AlgoOrderResponse is a USDⓈ-M Futures conditional (algo) order.
// Official REST fields: algoId, clientAlgoId, orderType, algoStatus,
// triggerPrice, quantity, reduceOnly, closePosition.
// See POST/GET/DELETE /fapi/v1/algoOrder and GET /fapi/v1/openAlgoOrders.
type AlgoOrderResponse struct {
	AlgoID        int64  `json:"algoId"`
	ClientAlgoID  string `json:"clientAlgoId"`
	AlgoType      string `json:"algoType"`
	OrderType     string `json:"orderType"`
	Type          string `json:"type"`
	Symbol        string `json:"symbol"`
	Side          string `json:"side"`
	PositionSide  string `json:"positionSide"`
	Quantity      string `json:"quantity"`
	AlgoStatus    string `json:"algoStatus"`
	TriggerPrice  string `json:"triggerPrice"`
	Price         string `json:"price"`
	WorkingType   string `json:"workingType"`
	ClosePosition bool   `json:"closePosition"`
	ReduceOnly    bool   `json:"reduceOnly"`
	ActualOrderID string `json:"actualOrderId"`
	ActualQty     string `json:"actualQty"`
	ActualPrice   string `json:"actualPrice"`
}

func (a AlgoOrderResponse) EffectiveType() string {
	if strings.TrimSpace(a.OrderType) != "" {
		return a.OrderType
	}
	return a.Type
}

// AsOrder maps an algo order onto the regular OrderResponse shape so
// guardian/execution ownership and stop matching can treat both books uniformly.
func (a AlgoOrderResponse) AsOrder() OrderResponse {
	return OrderResponse{
		OrderID:       a.AlgoID,
		ClientOrderID: a.ClientAlgoID,
		Symbol:        a.Symbol,
		Status:        a.AlgoStatus,
		AvgPrice:      a.ActualPrice,
		ExecutedQty:   a.ActualQty,
		OrigQty:       a.Quantity,
		Price:         a.Price,
		StopPrice:     a.TriggerPrice,
		Type:          a.EffectiveType(),
		Side:          a.Side,
		ReduceOnly:    a.ReduceOnly,
		ClosePosition: a.ClosePosition,
	}
}

func AlgoOrdersAsOrders(in []AlgoOrderResponse) []OrderResponse {
	out := make([]OrderResponse, 0, len(in))
	for _, a := range in {
		out = append(out, a.AsOrder())
	}
	return out
}

func (c *Client) PlaceAlgoOrder(ctx context.Context, p url.Values) (*AlgoOrderResponse, error) {
	body, err := c.Post(ctx, "/fapi/v1/algoOrder", p)
	if err != nil {
		return nil, err
	}
	var out AlgoOrderResponse
	return &out, json.Unmarshal(body, &out)
}

func (c *Client) GetAlgoOrder(ctx context.Context, clientAlgoID string, algoID int64) (*AlgoOrderResponse, error) {
	p := url.Values{}
	if clientAlgoID != "" {
		p.Set("clientAlgoId", clientAlgoID)
	}
	if algoID > 0 {
		p.Set("algoId", strconv.FormatInt(algoID, 10))
	}
	body, err := c.Get(ctx, "/fapi/v1/algoOrder", true, p)
	if err != nil {
		return nil, err
	}
	var out AlgoOrderResponse
	return &out, json.Unmarshal(body, &out)
}

func (c *Client) OpenAlgoOrders(ctx context.Context, symbol string) ([]AlgoOrderResponse, error) {
	p := url.Values{}
	p.Set("algoType", "CONDITIONAL")
	if symbol != "" {
		p.Set("symbol", symbol)
	}
	body, err := c.Get(ctx, "/fapi/v1/openAlgoOrders", true, p)
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || string(body) == "null" {
		return nil, nil
	}
	var out []AlgoOrderResponse
	return out, json.Unmarshal(body, &out)
}

func (c *Client) CancelAlgoOrder(ctx context.Context, algoID int64) error {
	p := url.Values{}
	p.Set("algoId", strconv.FormatInt(algoID, 10))
	_, err := c.Delete(ctx, "/fapi/v1/algoOrder", p)
	return err
}

func (c *Client) CancelAlgoOrderByClientID(ctx context.Context, clientAlgoID string) error {
	p := url.Values{}
	p.Set("clientAlgoId", clientAlgoID)
	_, err := c.Delete(ctx, "/fapi/v1/algoOrder", p)
	return err
}

// OpenOrdersAndAlgo returns regular open orders plus open conditional algo
// orders, with algo orders mapped onto OrderResponse.
func (c *Client) OpenOrdersAndAlgo(ctx context.Context, symbol string) ([]OrderResponse, error) {
	var (
		orders   []OrderResponse
		algos    []AlgoOrderResponse
		orderErr error
		algoErr  error
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		orders, orderErr = c.OpenOrders(ctx, symbol)
	}()
	go func() {
		defer wg.Done()
		algos, algoErr = c.OpenAlgoOrders(ctx, symbol)
	}()
	wg.Wait()
	if orderErr != nil {
		return nil, orderErr
	}
	if algoErr != nil {
		return nil, algoErr
	}
	return append(orders, AlgoOrdersAsOrders(algos)...), nil
}
