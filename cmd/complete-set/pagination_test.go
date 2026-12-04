package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/completeset"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
)

type pagedGamma struct {
	pages           map[int]polymarket.Result
	failAt          int
	offsets, limits []int
}

func (g *pagedGamma) FetchActiveMarkets(ctx context.Context, limit, offset int) (polymarket.Result, error) {
	g.offsets = append(g.offsets, offset)
	g.limits = append(g.limits, limit)
	if offset == g.failAt {
		return polymarket.Result{}, fmt.Errorf("catalog failed")
	}
	return g.pages[offset], nil
}
func (g *pagedGamma) FetchMarket(context.Context, string) (models.Market, error) {
	return models.Market{}, fmt.Errorf("unexpected single request")
}

type countedBooks struct {
	inner fakeBooks
	calls atomic.Int64
}

func (b *countedBooks) FetchOrderBook(ctx context.Context, id string) (models.TokenBook, error) {
	b.calls.Add(1)
	return b.inner.FetchOrderBook(ctx, id)
}
func page(base models.Market, ids ...string) polymarket.Result {
	r := polymarket.Result{RawRecords: len(ids)}
	for _, id := range ids {
		m := base
		m.ID = id
		r.Markets = append(r.Markets, m)
	}
	return r
}
func decodeReport(t *testing.T, out *bytes.Buffer) report {
	t.Helper()
	var r report
	if e := json.Unmarshal(out.Bytes(), &r); e != nil {
		t.Fatal(e, out.String())
	}
	return r
}
func TestPagesDeduplicateAndPreserveRawOffsets(t *testing.T) {
	m, o := cliFixture()
	o.limit = 2
	o.pages = 3
	g := &pagedGamma{failAt: -1, pages: map[int]polymarket.Result{0: page(m, "1", "2"), 2: page(m, "2", "3"), 4: {RawRecords: 1}}}
	b := &countedBooks{inner: fakeBooks{market: m}}
	var out bytes.Buffer
	if e := execute(context.Background(), g, b, o, &out); e != nil {
		t.Fatal(e)
	}
	r := decodeReport(t, &out)
	if fmt.Sprint(g.offsets) != "[0 2 4]" || r.RawRecords != 5 || r.DuplicateMarkets != 1 || len(r.Results) != 3 || r.StopReason != "short_page" || r.NextOffset == nil || *r.NextOffset != 5 || r.Summary.Priced != 3 || b.calls.Load() != 6 {
		t.Fatal(r, g.offsets, b.calls.Load())
	}
}
func TestFilteredFullPageDoesNotEndPagination(t *testing.T) {
	m, o := cliFixture()
	o.limit = 2
	o.pages = 2
	g := &pagedGamma{failAt: -1, pages: map[int]polymarket.Result{0: {RawRecords: 2}, 2: page(m, "1")}}
	var out bytes.Buffer
	if e := execute(context.Background(), g, fakeBooks{market: m}, o, &out); e != nil {
		t.Fatal(e)
	}
	r := decodeReport(t, &out)
	if r.PagesFetched != 2 || len(r.Results) != 1 || *r.NextOffset != 3 {
		t.Fatal(r)
	}
}
func TestMarketCapShrinksLastPageWithoutLosingRows(t *testing.T) {
	m, o := cliFixture()
	o.limit = 3
	o.pages = 3
	o.maxMarkets = 4
	g := &pagedGamma{failAt: -1, pages: map[int]polymarket.Result{0: page(m, "1", "2", "3"), 3: page(m, "4")}}
	var out bytes.Buffer
	if e := execute(context.Background(), g, fakeBooks{market: m}, o, &out); e != nil {
		t.Fatal(e)
	}
	r := decodeReport(t, &out)
	if fmt.Sprint(g.limits) != "[3 1]" || len(r.Results) != 4 || *r.NextOffset != 4 || r.StopReason != "market_limit" {
		t.Fatal(r, g.limits)
	}
}
func TestRequestBudgetReservesBothOutcomeRequests(t *testing.T) {
	m, o := cliFixture()
	o.limit = 2
	o.pages = 1
	o.maxRequests = 3
	g := &pagedGamma{failAt: -1, pages: map[int]polymarket.Result{0: page(m, "1", "2")}}
	b := &countedBooks{inner: fakeBooks{market: m}}
	var out bytes.Buffer
	if e := execute(context.Background(), g, b, o, &out); e != nil {
		t.Fatal(e)
	}
	r := decodeReport(t, &out)
	if r.GammaRequests+r.BookRequests != 3 || b.calls.Load() != 2 || !r.RequestBudgetExhausted || !r.Incomplete || r.Summary.Priced != 1 || r.Summary.Skipped != 1 || r.Counts["request_budget_skipped"] != 1 {
		t.Fatal(r)
	}
}
func TestCatalogFailureRetainsEarlierResults(t *testing.T) {
	m, o := cliFixture()
	o.limit = 1
	o.pages = 2
	o.reportPath = filepath.Join(t.TempDir(), "partial.json")
	g := &pagedGamma{failAt: 1, pages: map[int]polymarket.Result{0: page(m, "1")}}
	var out bytes.Buffer
	e := execute(context.Background(), g, fakeBooks{market: m}, o, &out)
	r := decodeReport(t, &out)
	if e == nil || !r.Incomplete || len(r.Results) != 1 || r.Summary.Priced != 1 || r.StopReason != "catalog_request_failed" || *r.NextOffset != 1 {
		t.Fatal(r, e)
	}
	saved, saveErr := os.ReadFile(o.reportPath)
	if saveErr != nil || !bytes.Equal(saved, out.Bytes()) {
		t.Fatal("partial report not preserved", saveErr)
	}

}
func TestRankingUsesExactSignedValuesAndSummarizesAll(t *testing.T) {
	r := report{Results: []completeset.Result{{MarketID: "a", Status: "non_positive_estimate", EstimatedDifference: "-10.000001"}, {MarketID: "b", Status: "non_positive_estimate", EstimatedDifference: "-0.100000"}, {MarketID: "c", Status: "positive_candidate_needs_review", EstimatedDifference: "0.000001"}, {MarketID: "d", Status: "fees_unknown"}, {MarketID: "e", Status: "below_minimum"}}}
	rankAndSummarize(&r)
	if r.Results[0].MarketID != "c" || r.Results[1].MarketID != "b" || r.Results[2].MarketID != "a" || r.Summary != (summary{Priced: 3, Skipped: 1, Unavailable: 1, Positive: 1}) {
		t.Fatal(r)
	}
}
func TestSavedReportIsCompleteAndTextTopOnlyLimitsDisplay(t *testing.T) {
	m, o := cliFixture()
	o.limit = 2
	o.top = 1
	o.format = "text"
	o.reportPath = filepath.Join(t.TempDir(), "scan.json")
	if e := os.WriteFile(o.reportPath, []byte("previous report"), 0600); e != nil {
		t.Fatal(e)
	}
	g := &pagedGamma{failAt: -1, pages: map[int]polymarket.Result{0: page(m, "1", "2")}}
	var out bytes.Buffer
	if e := execute(context.Background(), g, fakeBooks{market: m}, o, &out); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(o.reportPath)
	if e != nil {
		t.Fatal(e)
	}
	var r report
	if e = json.Unmarshal(b, &r); e != nil || len(r.Results) != 2 || r.Summary.Priced != 2 || !strings.Contains(out.String(), "Detailed rows shown: 1 of 2") || !strings.Contains(out.String(), "Saved JSON report:") {
		t.Fatal(r, e, out.String())
	}
	entries, e := os.ReadDir(filepath.Dir(o.reportPath))
	if e != nil || len(entries) != 1 {
		t.Fatal(entries, e)
	}
}
func TestReportSaveFailureIsReturnedAndTempIsRemoved(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "directory")
	if e := os.Mkdir(target, 0700); e != nil {
		t.Fatal(e)
	}
	if e := saveReport(target, report{}); e == nil {
		t.Fatal("directory replaced")
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 1 {
		t.Fatal(entries, e)
	}
}
func TestNewBoundsRejectedBeforeNetwork(t *testing.T) {
	for _, args := range [][]string{{"-pages", "0"}, {"-pages", "11"}, {"-max-markets", "0"}, {"-max-markets", "201"}, {"-max-requests", "0"}, {"-max-requests", "501"}, {"-top", "0"}, {"-top", "201"}, {"-market-id", "1", "-pages", "2"}} {
		if e := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); e == nil {
			t.Fatal(args)
		}
	}
}

func TestLegacyStressDoesNotDriveRankingOrPricedCount(t *testing.T) {
	r := report{Results: []completeset.Result{{MarketID: "legacy", Quantity: 100, ConservativeDifference: "1000"}, {MarketID: "negative", Quantity: 100, EstimatedDifference: "-1", ConservativeDifference: "1000"}, {MarketID: "positive", Quantity: 100, Status: "positive_candidate_needs_review", EstimatedDifference: "0.1", ConservativeDifference: "-1000"}}}
	rankAndSummarize(&r)
	if r.Results[0].MarketID != "positive" || r.Results[1].MarketID != "negative" || r.Summary.Priced != 2 || r.Summary.Positive != 1 {
		t.Fatal(r)
	}
}
