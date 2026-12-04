package main

import (
	"bytes"
	"context"
	"fmt"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/completeset"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type refreshBooks struct {
	market          models.Market
	mu              sync.Mutex
	calls           map[string]int
	unchanged, fail bool
}

func (b *refreshBooks) FetchOrderBook(ctx context.Context, id string) (models.TokenBook, error) {
	b.mu.Lock()
	b.calls[id]++
	count := b.calls[id]
	b.mu.Unlock()
	book, _ := (fakeBooks{market: b.market}).FetchOrderBook(ctx, id)
	if count == 1 || b.unchanged {
		book.Timestamp = time.Now().Add(-time.Hour)
	}
	if count > 1 && b.fail {
		return book, fmt.Errorf("refresh failed with a partial body")
	}
	return book, nil
}
func TestOneBoundedRefreshCanRecoverButCachedExchangeTimeCannot(t *testing.T) {
	for _, kind := range []string{"recover", "unchanged", "failure", "budget", "disabled_limit"} {
		t.Run(kind, func(t *testing.T) {
			m, o := cliFixture()
			o.refreshStale = true
			o.maxRefreshes = 1
			o.maxAutoQuantity = 10000
			b := &refreshBooks{market: m, calls: map[string]int{}, unchanged: kind == "unchanged", fail: kind == "failure"}
			if kind == "budget" {
				o.maxRequests = 3
			}
			if kind == "disabled_limit" {
				o.maxRefreshes = 0
			}
			var out bytes.Buffer
			e := execute(context.Background(), fakeGamma{m}, b, o, &out)
			r := decodeReport(t, &out)
			wantAttempts := 1
			if kind == "budget" || kind == "disabled_limit" {
				wantAttempts = 0
			}
			if r.RefreshAttempts != wantAttempts || r.BookRequests != 2+2*wantAttempts || r.Results[0].RefreshAttempts != wantAttempts {
				t.Fatal(r)
			}
			if kind == "recover" {
				if e != nil || r.Summary.Priced != 1 || r.RefreshedPriced != 1 {
					t.Fatal(r, e)
				}
			} else if r.Results[0].ConservativeDifference != "" {
				t.Fatal("invalid refresh leaked cost", r)
			}
			if (kind == "failure") != (e != nil) {
				t.Fatal(r, e)
			}
		})
	}
}
func TestAutomaticSizeUsesMinimumFeasibleGrossQuantity(t *testing.T) {
	m, o := cliFixture()
	o.autoSize = true
	o.maxAutoQuantity = 10000
	now := time.Now()
	b := models.TokenBook{AssetID: "11", ConditionID: m.ConditionID, Timestamp: now, ReceivedAt: now, Hash: "h", TickSize: 1, MinOrderSize: 5000000, Asks: []models.TokenLevel{{Price: 150, Size: 1000000000}}}
	n := b
	n.AssetID = "22"
	n.Asks = []models.TokenLevel{{Price: 9800, Size: 1000000000}}
	r, e := assessSnapshot(snapshot{market: m, y: b, n: n}, o, now)
	if e != nil || r.Quantity != 334 || r.Sizing == nil || r.Sizing.Selected != 334 || r.ConservativeDifference == "" {
		t.Fatal(r, e)
	}
	m.FeesEnabled = nil
	unknown, e := assessSnapshot(snapshot{market: m, y: b, n: n}, o, now)
	if e != nil || unknown.Status != "fees_unknown" || unknown.ConservativeDifference != "" {
		t.Fatal(unknown, e)
	}
	o.maxAutoQuantity = 100
	r, e = assessSnapshot(snapshot{market: m, y: b, n: n}, o, now)
	if e != nil || r.ConservativeDifference != "" || r.Sizing.Selected != 0 {
		t.Fatal(r, e)
	}
}
func TestRankNormalizesDifferentSelectedSizes(t *testing.T) {
	r := report{Results: []completeset.Result{{MarketID: "large", Quantity: 100, ConservativeDifference: "1.000000"}, {MarketID: "small", Quantity: 5, ConservativeDifference: "0.100000"}}}
	rankAndSummarize(&r)
	if r.Results[0].MarketID != "small" || r.Results[0].DifferencePerGrossPair != "0.020000000000" {
		t.Fatal(r)
	}
}
func TestResumeRequiresCompatibleBoundedCatalogReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prior.json")
	for _, body := range []string{`{"mode":"other","next_offset":100}`, `{"mode":"read_only_same_condition_complete_set_cost_scan"}`, `{"mode":"read_only_same_condition_complete_set_cost_scan","next_offset":-1}`, `{} {}`} {
		os.WriteFile(path, []byte(body), 0600)
		if _, e := resumeOffset(path); e == nil {
			t.Fatal(body)
		}
	}
	os.WriteFile(path, []byte(`{"mode":"read_only_same_condition_complete_set_cost_scan","next_offset":100,"results":[]}`), 0600)
	if next, e := resumeOffset(path); e != nil || next != 100 {
		t.Fatal(next, e)
	}
	for _, args := range [][]string{{"-resume-from", path, "-offset", "0"}, {"-resume-from", path, "-market-id", "1"}, {"-max-auto-quantity", "0"}, {"-max-auto-quantity", "1000001"}, {"-max-refreshes", "201"}, {"-max-refreshes", "-1"}} {
		if e := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); e == nil {
			t.Fatal(args)
		}
	}
}
