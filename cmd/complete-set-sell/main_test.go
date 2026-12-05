package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
)

type fakeGamma struct{ market models.Market }

func (g fakeGamma) FetchMarket(context.Context, string) (models.Market, error) { return g.market, nil }
func (g fakeGamma) FetchActiveMarkets(context.Context, int, int) (polymarket.Result, error) {
	return polymarket.Result{Markets: []models.Market{g.market}, RawRecords: 1}, nil
}

type fakeBooks struct {
	market                               models.Market
	mu                                   sync.Mutex
	calls                                map[string]int
	staleFirst, unchanged, fail, partial bool
}

func (b *fakeBooks) FetchOrderBook(ctx context.Context, id string) (models.TokenBook, error) {
	b.mu.Lock()
	b.calls[id]++
	count := b.calls[id]
	b.mu.Unlock()
	now := time.Now().UTC()
	stamp := now
	if b.unchanged || (b.staleFirst && count == 1) {
		stamp = now.Add(-time.Hour)
	}
	book := models.TokenBook{AssetID: id, ConditionID: b.market.ConditionID, Hash: "hash", Timestamp: stamp, ReceivedAt: now, TickSize: 100, MinOrderSize: 5000000,
		Bids: []models.TokenLevel{{Price: 6000, Size: 200000000}}}
	if b.fail || (b.partial && count > 1) {
		return book, fmt.Errorf("book failed with partial body")
	}
	return book, nil
}
func cliFixture() (models.Market, options) {
	yes, no := true, false
	m := models.Market{ID: "1", Question: "Question\nwith controls", ProtocolVersion: "v1", ConditionID: "0x" + strings.Repeat("a", 64), AcceptingOrders: &yes, OrderBookEnabled: &yes, Archived: &no, NegativeRisk: &no,
		OrderMinNotional: json.RawMessage(`5`), FeesEnabled: &no, Outcomes: []models.Outcome{{Name: "Yes", TokenID: "11"}, {Name: "No", TokenID: "22"}}}
	return m, options{limit: 1, levels: 50, maxRequests: 100, quantity: 100, cap: 10000, format: "json", maxAge: time.Minute, maxSkew: 3 * time.Second}
}
func decode(t *testing.T, out *bytes.Buffer) report {
	t.Helper()
	var r report
	if e := json.Unmarshal(out.Bytes(), &r); e != nil {
		t.Fatal(e, out.String())
	}
	return r
}
func TestCLIReportsConditionalSaleWithoutAsks(t *testing.T) {
	m, o := cliFixture()
	var out bytes.Buffer
	if e := execute(context.Background(), fakeGamma{m}, &fakeBooks{market: m, calls: map[string]int{}}, o, &out); e != nil {
		t.Fatal(e)
	}
	r := decode(t, &out)
	if r.Mode != "read_only_same_condition_sell_proceeds_scan" || r.Priced != 1 || r.Positive != 1 || r.Results[0].Difference != "20.0000000000" || r.Results[0].VerifiedArbitrage || r.BookRequests != 2 || *r.NextOffset != 1 {
		t.Fatal(r)
	}
	out.Reset()
	if e := render(&out, r); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "Question with controls") || !strings.Contains(out.String(), "NOT verified profit") || !strings.Contains(out.String(), "split route") {
		t.Fatal(out.String())
	}
}
func TestAutoSizingAndPairedBudget(t *testing.T) {
	for _, budget := range []int{2, 3} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			m, o := cliFixture()
			o.auto = true
			o.maxRequests = budget
			b := &fakeBooks{market: m, calls: map[string]int{}}
			var out bytes.Buffer
			e := execute(context.Background(), fakeGamma{m}, b, o, &out)
			r := decode(t, &out)
			if budget == 2 {
				if e == nil || r.BookRequests != 0 || r.Priced != 0 || !r.RequestBudgetExhausted || r.Results[0].Status != "request_budget_skipped" {
					t.Fatal(r, e)
				}
			} else {
				if e != nil || r.Results[0].Quantity != 9 || r.Results[0].Sizing.Selected != 9 || r.Priced != 1 {
					t.Fatal(r, e)
				}
			}
		})
	}
}
func TestFreshnessRefreshAndPartialFailureWithholdPricing(t *testing.T) {
	for _, kind := range []string{"stale", "recover", "unchanged", "partial", "budget", "initial_failure"} {
		t.Run(kind, func(t *testing.T) {
			m, o := cliFixture()
			o.refresh = kind != "stale"
			b := &fakeBooks{market: m, calls: map[string]int{}, staleFirst: true, unchanged: kind == "unchanged", partial: kind == "partial", fail: kind == "initial_failure"}
			if kind == "budget" {
				o.maxRequests = 3
			}
			var out bytes.Buffer
			err := execute(context.Background(), fakeGamma{m}, b, o, &out)
			r := decode(t, &out)
			if kind == "recover" {
				if err != nil || r.RefreshAttempts != 1 || r.BookRequests != 4 || r.Priced != 1 {
					t.Fatal(r, err)
				}
			} else {
				if r.Priced != 0 || r.Results[0].Difference != "" || r.Results[0].NetProceeds != "" || r.Results[0].YesDepth != nil {
					t.Fatal(r, err)
				}
				if (kind == "partial" || kind == "initial_failure" || kind == "budget") && err == nil {
					t.Fatal("failure not returned", r)
				}
			}
		})
	}
}
func TestInvalidBoundsBeforeNetworkAndAtomicSave(t *testing.T) {
	for _, args := range [][]string{{"-depth-levels", "0"}, {"-depth-levels", "1001"}, {"-quantity", "0"}, {"-quantity", "1000001"}, {"-limit", "21"}, {"-max-requests", "0"}, {"-format", "yaml"}, {"-market-id", "bad"}, {"-offset", "-1"}, {"-max-age", "0"}, {"unexpected"}} {
		if e := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); e == nil {
			t.Fatal(args)
		}
	}
	path := filepath.Join(t.TempDir(), "report.json")
	if e := save(path, report{Mode: "old"}); e != nil {
		t.Fatal(e)
	}
	if e := save(path, report{Mode: "new"}); e != nil {
		t.Fatal(e)
	}
	data, _ := os.ReadFile(path)
	var r report
	if e := json.Unmarshal(data, &r); e != nil || r.Mode != "new" {
		t.Fatal(string(data), e)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatal(entries)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
}
