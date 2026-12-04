package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
)

type fakeGamma struct{ market models.Market }

func (g fakeGamma) FetchActiveMarkets(context.Context, int, int) (polymarket.Result, error) {
	return polymarket.Result{Markets: []models.Market{g.market}}, nil
}
func (g fakeGamma) FetchMarket(context.Context, string) (models.Market, error) { return g.market, nil }

type fakeBooks struct {
	market models.Market
	fail   bool
	old    bool
}

func (b fakeBooks) FetchOrderBook(ctx context.Context, id string) (models.TokenBook, error) {
	if b.fail {
		return models.TokenBook{}, fmt.Errorf("unavailable")
	}
	now := time.Now().UTC()
	stamp := now
	if b.old {
		stamp = now.Add(-time.Hour)
	}
	return models.TokenBook{AssetID: id, ConditionID: b.market.ConditionID, Timestamp: stamp, ReceivedAt: now, Hash: "hash", TickSize: 100, MinOrderSize: 5000000, Asks: []models.TokenLevel{{Price: 4000, Size: 200000000}}}, nil
}
func cliFixture() (models.Market, options) {
	yes, no := true, false
	m := models.Market{ID: "1", Question: "Title\nwith controls", ProtocolVersion: "v1", ConditionID: "0x" + strings.Repeat("a", 64), AcceptingOrders: &yes, OrderBookEnabled: &yes, Archived: &no, NegativeRisk: &no, OrderMinNotional: json.RawMessage(`5`), FeesEnabled: &no, Outcomes: []models.Outcome{{Name: "Yes", TokenID: "11"}, {Name: "No", TokenID: "22"}}}
	return m, options{pages: 1, maxMarkets: 100, maxRequests: 250, top: 10, limit: 1, quantity: 100, format: "json", maxAge: time.Minute, maxSkew: 3 * time.Second}
}
func TestCLIReportsCostWithoutApproval(t *testing.T) {
	m, o := cliFixture()
	var out bytes.Buffer
	if e := execute(context.Background(), fakeGamma{m}, fakeBooks{market: m}, o, &out); e != nil {
		t.Fatal(e)
	}
	var r report
	if e := json.Unmarshal(out.Bytes(), &r); e != nil {
		t.Fatal(e)
	}
	if len(r.Results) != 1 || r.Results[0].Status != "positive_candidate_needs_review" || r.Results[0].VerifiedArbitrage || r.NextOffset == nil || *r.NextOffset != 1 {
		t.Fatal(r)
	}
	out.Reset()
	if e := render(&out, r); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "Title with controls") || !strings.Contains(out.String(), "NOT guaranteed profit") {
		t.Fatal(out.String())
	}
}
func TestCLIRetainsFailuresAndWithholdsStaleComparisons(t *testing.T) {
	m, o := cliFixture()
	var out bytes.Buffer
	e := execute(context.Background(), fakeGamma{m}, fakeBooks{market: m, fail: true}, o, &out)
	var r report
	if e == nil || json.Unmarshal(out.Bytes(), &r) != nil || !r.Incomplete || r.Results[0].Status != "book_unavailable" || r.Results[0].ConservativeDifference != "" {
		t.Fatal(r, e)
	}
	out.Reset()
	e = execute(context.Background(), fakeGamma{m}, fakeBooks{market: m, old: true}, o, &out)
	if e != nil || json.Unmarshal(out.Bytes(), &r) != nil || r.Results[0].Status != "stale_or_invalid_snapshot" || r.Results[0].ConservativeDifference != "" {
		t.Fatal(r, e)
	}
}
func TestInvalidFlagsBeforeNetwork(t *testing.T) {
	for _, args := range [][]string{{"-limit", "21"}, {"-quantity", "0"}, {"-quantity", "1000001"}, {"-offset", "-1"}, {"-max-age", "0"}, {"-max-skew", "0"}, {"-timeout", "0"}, {"-format", "yaml"}, {"-market-id", "1", "-offset", "1"}, {"-market-id", "abc"}, {"unexpected"}} {
		if e := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); e == nil {
			t.Fatal(args)
		}
	}
}

type badWriter struct{}

func (badWriter) Write([]byte) (int, error) { return 0, fmt.Errorf("failed writer") }
func TestWriterFailurePropagates(t *testing.T) {
	m, o := cliFixture()
	if e := execute(context.Background(), fakeGamma{m}, fakeBooks{market: m}, o, badWriter{}); e == nil {
		t.Fatal("writer error lost")
	}
}
