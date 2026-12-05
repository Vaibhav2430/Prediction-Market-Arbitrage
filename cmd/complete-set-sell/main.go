// complete-set-sell researches conditional proceeds using public bid books only.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/completeset"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
)

type gammaReader interface {
	FetchMarket(context.Context, string) (models.Market, error)
	FetchActiveMarkets(context.Context, int, int) (polymarket.Result, error)
}
type bookReader interface {
	FetchOrderBook(context.Context, string) (models.TokenBook, error)
}
type options struct {
	id, format, report                 string
	limit, offset, levels, maxRequests int
	quantity, cap                      int64
	auto, refresh                      bool
	timeout, maxAge, maxSkew           time.Duration
}
type report struct {
	PricingModel           string                   `json:"pricing_model"`
	Mode                   string                   `json:"mode"`
	Note                   string                   `json:"note"`
	CompletedAt            time.Time                `json:"completed_at"`
	GammaRequests          int                      `json:"gamma_requests"`
	BookRequests           int                      `json:"order_book_requests"`
	RequestLimit           int                      `json:"request_limit"`
	AutomaticSizing        bool                     `json:"automatic_sizing"`
	ShareCap               int64                    `json:"share_cap"`
	BidLevels              int                      `json:"maximum_bid_levels_per_side"`
	RefreshAttempts        int                      `json:"paired_book_refresh_attempts"`
	RequestBudgetExhausted bool                     `json:"request_budget_exhausted"`
	InvalidRecords         int                      `json:"invalid_records_skipped"`
	DuplicateMarkets       int                      `json:"duplicate_markets_omitted"`
	RawRecords             int                      `json:"raw_catalog_records"`
	Offset                 int                      `json:"catalog_offset"`
	Limit                  int                      `json:"catalog_limit"`
	NextOffset             *int                     `json:"next_offset_hint,omitempty"`
	Priced                 int                      `json:"priced"`
	Positive               int                      `json:"positive_candidates_need_inventory_review"`
	Counts                 map[string]int           `json:"status_counts"`
	Results                []completeset.SellResult `json:"results"`
	Warnings               []string                 `json:"warnings"`
	Incomplete             bool                     `json:"incomplete"`
}
type snapshot struct {
	market         models.Market
	y, n           models.TokenBook
	status, reason string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "complete-set-sell:", err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	o := options{}
	f := flag.NewFlagSet("complete-set-sell", flag.ContinueOnError)
	f.SetOutput(errOut)
	f.StringVar(&o.id, "market-id", "", "one Gamma ID instead of a bounded catalog page")
	f.StringVar(&o.format, "format", "text", "text or json")
	f.StringVar(&o.report, "report", "", "atomically save complete JSON to this explicit path")
	f.IntVar(&o.limit, "limit", 5, "catalog page size, 1..20")
	f.IntVar(&o.offset, "offset", 0, "catalog raw-record offset, 0..1000000000")
	f.IntVar(&o.levels, "depth-levels", 50, "maximum bid levels per side, 1..1000")
	f.IntVar(&o.maxRequests, "max-requests", 100, "Gamma plus individual book request cap, 1..500")
	f.Int64Var(&o.quantity, "quantity", 100, "shares of existing YES and NO inventory to sell, 1..1000000")
	f.Int64Var(&o.cap, "max-auto-quantity", 10000, "hypothetical automatic inventory cap, 1..1000000")
	f.BoolVar(&o.auto, "auto-size", false, "smallest whole-share size meeting both legs' minimums")
	f.BoolVar(&o.refresh, "refresh-stale", false, "retry each stale/skewed pair once within request budget")
	f.DurationVar(&o.timeout, "timeout", 60*time.Second, "overall timeout")
	f.DurationVar(&o.maxAge, "max-age", 60*time.Second, "maximum exchange and receipt age at final evaluation")
	f.DurationVar(&o.maxSkew, "max-skew", 3*time.Second, "maximum YES/NO timestamp and receipt skew")
	if err := f.Parse(args); err != nil {
		return err
	}
	if len(o.id) > 30 || f.NArg() != 0 || o.limit < 1 || o.limit > 20 || o.offset < 0 || o.offset > 1000000000 || o.maxRequests < 1 || o.maxRequests > 500 ||
		o.cap < 1 || o.cap > 1000000 || o.timeout <= 0 || o.maxAge <= 0 || o.maxSkew <= 0 ||
		(o.format != "text" && o.format != "json") || (o.id != "" && o.offset != 0) {
		return fmt.Errorf("invalid bounds or flags; see -help")
	}
	if err := completeset.ValidateSellBounds(o.quantity, o.levels); err != nil {
		return err
	}
	for _, ch := range o.id {
		if ch < '0' || ch > '9' {
			return fmt.Errorf("market ID must be decimal digits")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	return execute(ctx, polymarket.NewClient(), polymarket.NewBookClient(), o, out)
}

func assess(s snapshot, o options, now time.Time) (completeset.SellResult, error) {
	if s.status != "" {
		return blank(s, o.quantity, o.levels, now, s.status, s.reason), nil
	}
	r, err := completeset.AssessSell(s.market, s.y, s.n, o.quantity, now, o.maxAge, o.maxSkew, o.levels)
	if err != nil || !o.auto {
		return r, err
	}
	switch r.Status {
	case "below_minimum", "insufficient_bid_liquidity", "fees_unknown", "non_positive_estimate", "positive_candidate_needs_inventory_review":
	default:
		return r, nil
	}
	sizing := completeset.SelectSellQuantity(s.market, s.y, s.n, o.cap, o.levels)
	quantity := sizing.Selected
	if quantity == 0 {
		quantity = o.cap
	}
	r, err = completeset.AssessSell(s.market, s.y, s.n, quantity, now, o.maxAge, o.maxSkew, o.levels)
	r.Sizing = &sizing
	if sizing.Selected == 0 && r.Difference != "" {
		return completeset.SellResult{}, fmt.Errorf("sell sizing disagrees with bid constraints")
	}
	return r, err
}
func blank(s snapshot, q int64, levels int, now time.Time, status, reason string) completeset.SellResult {
	return completeset.SellResult{MarketID: s.market.ID, Question: s.market.Question, ConditionID: s.market.ConditionID, Version: s.market.ProtocolVersion,
		Rules: s.market.Description, Quantity: q, DepthLevels: levels, YesBook: s.y, NoBook: s.n, EvaluatedAt: now, Status: status, Reason: reason,
		InventoryStatus: "unverified: balances, approvals and split route not checked"}
}
func fetch(ctx context.Context, books bookReader, s *snapshot) {
	var ey, en error
	var wg sync.WaitGroup
	wg.Add(2)
	yes, no, _ := s.market.YesNoOutcomes()
	go func() { defer wg.Done(); s.y, ey = books.FetchOrderBook(ctx, yes.TokenID) }()
	go func() { defer wg.Done(); s.n, en = books.FetchOrderBook(ctx, no.TokenID) }()
	wg.Wait()
	if ey != nil || en != nil {
		s.status, s.reason = "book_unavailable", fmt.Sprintf("YES: %v; NO: %v", ey, en)
	}
}
func execute(ctx context.Context, gamma gammaReader, books bookReader, o options, out io.Writer) error {
	r := report{PricingModel: "documented_collateral_sell_fee_estimate_v1", Mode: "read_only_same_condition_sell_proceeds_scan", RequestLimit: o.maxRequests, AutomaticSizing: o.auto, ShareCap: o.cap, BidLevels: o.levels,
		Offset: o.offset, Limit: o.limit, Counts: map[string]int{}, Results: []completeset.SellResult{}, Warnings: []string{},
		Note: "Conditional sale of existing balanced YES/NO inventory into actual bids. Nominal collateral benchmark only, not acquisition cost or verified profit. Balances, approvals and split route are unverified. No orders, credentials or position operations."}
	r.GammaRequests = 1
	var markets []models.Market
	if o.id != "" {
		m, err := gamma.FetchMarket(ctx, o.id)
		if err != nil {
			r.Incomplete = true
			r.Warnings = append(r.Warnings, err.Error())
		} else {
			markets = []models.Market{m}
		}
	} else {
		page, err := gamma.FetchActiveMarkets(ctx, o.limit, o.offset)
		if err != nil {
			r.Incomplete = true
			r.Warnings = append(r.Warnings, err.Error())
		} else {
			r.RawRecords = page.RawRecords
			r.InvalidRecords = len(page.Warnings)
			if r.RawRecords > o.limit || len(page.Markets) > o.limit || r.RawRecords < len(page.Markets)+len(page.Warnings) {
				r.Incomplete = true
				r.Warnings = append(r.Warnings, "Invalid bounded catalog page; withheld")
			} else {
				markets = page.Markets
				if page.RawRecords > 0 {
					next := o.offset + page.RawRecords
					r.NextOffset = &next
				}
				for _, warning := range page.Warnings {
					r.Warnings = append(r.Warnings, warning.Error())
				}
				if r.InvalidRecords > 0 {
					r.Incomplete = true
				}
			}
		}
	}
	seen := map[string]bool{}
	captured := []snapshot{}
	for _, m := range markets {
		if seen[m.ID] {
			r.DuplicateMarkets++
			continue
		}
		seen[m.ID] = true
		s := snapshot{market: m}
		if status, reason := completeset.ValidateMarket(m); status != "" {
			s.status, s.reason = status, reason
		} else if r.GammaRequests+r.BookRequests+2 > o.maxRequests {
			s.status, s.reason = "request_budget_skipped", "Both outcome requests must fit the remaining budget"
			r.RequestBudgetExhausted, r.Incomplete = true, true
		} else {
			r.BookRequests += 2
			fetch(ctx, books, &s)
			if s.status != "" {
				r.Incomplete = true
			}
		}
		captured = append(captured, s)
	}
	if o.refresh {
		for i := range captured {
			s := &captured[i]
			value, err := assess(*s, o, time.Now().UTC())
			if err != nil {
				continue
			}
			if value.Status != "stale_or_invalid_snapshot" && value.Status != "snapshot_skew" {
				continue
			}
			if r.GammaRequests+r.BookRequests+2 > o.maxRequests {
				r.RequestBudgetExhausted, r.Incomplete = true, true
				continue
			}
			r.BookRequests += 2
			r.RefreshAttempts++
			fetch(ctx, books, s)
			if s.status != "" {
				r.Incomplete = true
			}
		}
	}
	r.CompletedAt = time.Now().UTC()
	for _, s := range captured {
		value, err := assess(s, o, r.CompletedAt)
		if err != nil {
			value = blank(s, o.quantity, o.levels, r.CompletedAt, "invalid_quote", err.Error())
			r.Incomplete = true
		}
		r.Counts[value.Status]++
		if value.Difference != "" {
			r.Priced++
			if value.Status == "positive_candidate_needs_inventory_review" {
				r.Positive++
			}
		}
		r.Results = append(r.Results, value)
	}
	sort.SliceStable(r.Results, func(i, j int) bool {
		a, aok := new(big.Rat).SetString(r.Results[i].Difference)
		b, bok := new(big.Rat).SetString(r.Results[j].Difference)
		if aok != bok {
			return aok
		}
		if aok {
			a.Quo(a, big.NewRat(r.Results[i].Quantity, 1))
			b.Quo(b, big.NewRat(r.Results[j].Quantity, 1))
			if a.Cmp(b) != 0 {
				return a.Cmp(b) > 0
			}
		}
		return r.Results[i].MarketID < r.Results[j].MarketID
	})
	r.Warnings = append(r.Warnings, "Separate bid snapshots are not an atomic or executable package. Actual fills and fill-level fee rounding can differ.",
		"Gross inventory must already exist or be created through a verified split route; neither balances nor route eligibility are checked. No short selling is assumed.",
		"The nominal benchmark is not verified acquisition cost, opportunity cost or profit. Splitting, funding, conversion, gas and other operational costs are excluded; collateral parity is assumed.",
		"Both CLOB share size and Gamma collateral-notional minimums are enforced conservatively. Unknown fees withhold proceeds. Negative-risk and protocol identity gates remain required.",
		"Next offset counts fetched raw catalog records, not successful books. A short bounded sample and changing offset pagination do not establish full-catalog coverage.")
	if o.report != "" {
		if err := save(o.report, r); err != nil {
			return err
		}
	}
	var err error
	if o.format == "json" {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(r)
	} else {
		err = render(out, r)
	}
	if err != nil {
		return err
	}
	if r.Incomplete {
		return fmt.Errorf("incomplete sell-side scan; retained results and warnings explain omissions")
	}
	return nil
}
func save(path string, r report) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".complete-set-sell-*.json")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(r); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp, path)
}
func clean(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}
func render(out io.Writer, r report) error {
	var b strings.Builder
	fmt.Fprintln(&b, "Polymarket YES + NO — read-only conditional SELL proceeds")
	fmt.Fprintln(&b, r.Note)
	fmt.Fprintf(&b, "%d markets; %d priced; %d positive candidates requiring inventory review. Requests: %d Gamma + %d books / %d.\n", len(r.Results), r.Priced, r.Positive, r.GammaRequests, r.BookRequests, r.RequestLimit)
	for _, v := range r.Results {
		fmt.Fprintf(&b, "\n%s [ID %s] — %s\n  Required inventory: %d YES and %d NO shares | capacity within %d bid levels: %d pairs\n", clean(v.Question), clean(v.MarketID), v.Status, v.Quantity, v.Quantity, v.DepthLevels, v.Available)
		if v.YesDepth != nil && v.NoDepth != nil {
			fmt.Fprintf(&b, "  Weighted bid YES: %s (%d levels) | NO: %s (%d levels)\n  Gross proceeds: %s | estimated fees: %s | net proceeds: %s\n  Nominal collateral benchmark: %s | difference: %s (NOT verified profit)\n", v.YesDepth.WeightedAverage, len(v.YesDepth.Fills), v.NoDepth.WeightedAverage, len(v.NoDepth.Fills), v.GrossProceeds, v.Fees, v.NetProceeds, v.Benchmark, v.Difference)
		}
		if v.Sizing != nil {
			fmt.Fprintln(&b, "  Size selection:", clean(v.Sizing.Reason))
		}
		fmt.Fprintln(&b, "  Inventory:", v.InventoryStatus)
		fmt.Fprintln(&b, "  Reason:", clean(v.Reason))
	}
	if r.NextOffset != nil {
		fmt.Fprintln(&b, "Next raw catalog offset hint:", *r.NextOffset)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintln(&b, "Note:", clean(warning))
	}
	_, err := io.WriteString(out, b.String())
	return err
}
