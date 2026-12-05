// complete-set scans bounded public Polymarket pages without credentials.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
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
	FetchActiveMarkets(context.Context, int, int) (polymarket.Result, error)
	FetchMarket(context.Context, string) (models.Market, error)
}
type bookReader interface {
	FetchOrderBook(context.Context, string) (models.TokenBook, error)
}
type options struct {
	autoSize, refreshStale              bool
	maxAutoQuantity                     int64
	maxRefreshes                        int
	depthLevels                         int
	resumePath                          string
	pages, maxMarkets, maxRequests, top int
	reportPath                          string
	id, format                          string
	limit, offset                       int
	quantity                            int64
	timeout, maxAge, maxSkew            time.Duration
}
type summary struct {
	Priced      int `json:"priced"`
	Skipped     int `json:"skipped"`
	Unavailable int `json:"unavailable"`
	Positive    int `json:"positive_candidates_need_review"`
}
type report struct {
	DepthLevels            int                  `json:"maximum_ask_levels_per_side"`
	BestAskPriced          int                  `json:"same_snapshot_best_ask_priced"`
	AdditionalDepthPriced  int                  `json:"additional_markets_priced_with_depth"`
	PricingModel           string               `json:"pricing_model"`
	AutomaticSizing        bool                 `json:"automatic_sizing"`
	MaximumAutoQuantity    int64                `json:"maximum_auto_quantity"`
	RefreshEnabled         bool                 `json:"refresh_enabled"`
	RefreshLimit           int                  `json:"refresh_limit"`
	RefreshAttempts        int                  `json:"refresh_attempts"`
	RefreshedPriced        int                  `json:"refreshed_markets_priced"`
	ResumedFrom            string               `json:"resumed_from,omitempty"`
	PagesFetched           int                  `json:"pages_fetched"`
	RawRecords             int                  `json:"raw_records_seen"`
	DuplicateMarkets       int                  `json:"duplicate_markets_omitted"`
	GammaRequests          int                  `json:"gamma_requests"`
	BookRequests           int                  `json:"order_book_requests"`
	RequestLimit           int                  `json:"request_limit"`
	MarketLimit            int                  `json:"market_limit"`
	PageLimit              int                  `json:"maximum_pages"`
	StopReason             string               `json:"catalog_stop_reason"`
	RequestBudgetExhausted bool                 `json:"request_budget_exhausted"`
	Summary                summary              `json:"summary"`
	DisplayTop             int                  `json:"display_top"`
	SavedReport            string               `json:"saved_report,omitempty"`
	Mode                   string               `json:"mode"`
	CompletedAt            time.Time            `json:"completed_at"`
	Limit                  int                  `json:"page_limit"`
	Offset                 int                  `json:"page_offset"`
	NextOffset             *int                 `json:"next_offset,omitempty"`
	Note                   string               `json:"note"`
	Warnings               []string             `json:"warnings"`
	Results                []completeset.Result `json:"results"`
	Counts                 map[string]int       `json:"status_counts"`
	InvalidRecords         int                  `json:"invalid_records_skipped"`
	Incomplete             bool                 `json:"incomplete"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e := run(ctx, os.Args[1:], os.Stdout, os.Stderr); e != nil {
		fmt.Fprintln(os.Stderr, "complete-set:", e)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	f := flag.NewFlagSet("complete-set", flag.ContinueOnError)
	f.SetOutput(errOut)
	o := options{}
	f.StringVar(&o.id, "market-id", "", "single active Gamma market ID instead of catalog page")
	f.IntVar(&o.limit, "limit", 5, "catalog records per page, 1..20")
	f.IntVar(&o.offset, "offset", 0, "Gamma record offset, 0..1000000000")
	f.IntVar(&o.pages, "pages", 1, "maximum catalog pages, 1..10")
	f.IntVar(&o.maxMarkets, "max-markets", 100, "maximum unique markets to evaluate, 1..200")
	f.IntVar(&o.maxRequests, "max-requests", 250, "maximum Gamma plus individual book requests, 1..500")
	f.IntVar(&o.depthLevels, "depth-levels", 1, "maximum ask price levels per side, 1..1000; 1 preserves best-ask mode")
	f.IntVar(&o.top, "top", 10, "maximum detailed text rows, 1..200; JSON retains all")
	f.StringVar(&o.reportPath, "report", "", "save the complete JSON report atomically to this path")
	f.BoolVar(&o.autoSize, "auto-size", false, "choose the smallest feasible gross size for each market")
	f.Int64Var(&o.maxAutoQuantity, "max-auto-quantity", 10000, "automatic sizing share cap, 1..1000000")
	f.BoolVar(&o.refreshStale, "refresh-stale", false, "retry both books once for stale/skewed snapshots")
	f.IntVar(&o.maxRefreshes, "max-refreshes", 20, "maximum market refreshes, 0..200; all count against request budget")
	f.StringVar(&o.resumePath, "resume-from", "", "start at next_offset from a previous complete-set JSON report")
	f.Int64Var(&o.quantity, "quantity", 100, "gross whole shares requested on each side, 1..1000000")
	f.StringVar(&o.format, "format", "text", "text or json")
	f.DurationVar(&o.timeout, "timeout", 60*time.Second, "overall read-only timeout")
	f.DurationVar(&o.maxAge, "max-age", 60*time.Second, "maximum snapshot and receipt age at final evaluation")
	f.DurationVar(&o.maxSkew, "max-skew", 3*time.Second, "maximum YES/NO timestamp and receipt skew")
	if e := f.Parse(args); e != nil {
		if e == flag.ErrHelp {
			return nil
		}
		return e
	}
	if o.depthLevels < 1 || o.depthLevels > 1000 || o.maxAutoQuantity < 1 || o.maxAutoQuantity > 1000000 || o.maxRefreshes < 0 || o.maxRefreshes > 200 || o.pages < 1 || o.pages > 10 || o.maxMarkets < 1 || o.maxMarkets > 200 || o.maxRequests < 1 || o.maxRequests > 500 || o.top < 1 || o.top > 200 || (o.id != "" && o.pages != 1) || f.NArg() != 0 || o.limit < 1 || o.limit > 20 || o.offset < 0 || o.offset > 1000000000 || o.quantity < 1 || o.quantity > 1000000 || o.timeout <= 0 || o.maxAge <= 0 || o.maxSkew <= 0 || (o.format != "text" && o.format != "json") || (o.id != "" && o.offset != 0) {
		return fmt.Errorf("invalid bounds, market selection, format or timeouts; see -help")
	}
	if o.resumePath != "" {
		explicitOffset := false
		f.Visit(func(v *flag.Flag) {
			if v.Name == "offset" {
				explicitOffset = true
			}
		})
		if explicitOffset || o.id != "" {
			return fmt.Errorf("resume-from cannot be combined with offset or market-id")
		}
		next, e := resumeOffset(o.resumePath)
		if e != nil {
			return e
		}
		o.offset = next
	}
	if o.id != "" {
		if len(o.id) > 30 {
			return fmt.Errorf("invalid market ID")
		}
		for _, c := range o.id {
			if c < '0' || c > '9' {
				return fmt.Errorf("invalid market ID")
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	return execute(ctx, polymarket.NewClient(), polymarket.NewBookClient(), o, out)
}
func execute(ctx context.Context, gamma gammaReader, books bookReader, o options, out io.Writer) error {
	r := report{DepthLevels: selectedDepth(o), PricingModel: "documented_collateral_fee_model_v2", AutomaticSizing: o.autoSize, MaximumAutoQuantity: o.maxAutoQuantity, RefreshEnabled: o.refreshStale, RefreshLimit: o.maxRefreshes, ResumedFrom: o.resumePath, PageLimit: o.pages, MarketLimit: o.maxMarkets, RequestLimit: o.maxRequests, DisplayTop: o.top, SavedReport: o.reportPath, Mode: "read_only_same_condition_complete_set_cost_scan", Limit: o.limit, Offset: o.offset, Warnings: []string{}, Results: []completeset.Result{}, Counts: map[string]int{}, Note: "Conditional cost research only, not executable or verified arbitrage. One YES and one NO of the same condition form a nominal 1-collateral benchmark only if net balances and the applicable merge/redemption path support it. No orders, credentials, balances or position operations."}

	var markets []models.Market
	failed := false
	if o.id != "" {
		r.GammaRequests++
		m, e := gamma.FetchMarket(ctx, o.id)
		if e != nil {
			return e
		}
		if m.ID != o.id {
			return fmt.Errorf("Gamma identity mismatch")
		}
		markets = []models.Market{m}
		r.RawRecords = 1
		r.StopReason = "single_market"
	} else {
		seen := map[string]bool{}
		offset := o.offset
		r.StopReason = "page_limit"
		for pageIndex := 0; pageIndex < o.pages; pageIndex++ {
			if err := ctx.Err(); err != nil {
				r.StopReason = "context_canceled"
				r.Warnings = append(r.Warnings, err.Error())
				failed = true
				break
			}
			if len(markets) >= o.maxMarkets {
				r.StopReason = "market_limit"
				break
			}
			if r.GammaRequests+r.BookRequests >= o.maxRequests {
				r.RequestBudgetExhausted = true
				r.StopReason = "request_budget"
				break
			}
			limit := o.limit
			if remaining := o.maxMarkets - len(markets); remaining < limit {
				limit = remaining
			}
			r.GammaRequests++
			page, e := gamma.FetchActiveMarkets(ctx, limit, offset)
			if e != nil {
				r.StopReason = "catalog_request_failed"
				r.Warnings = append(r.Warnings, "Gamma: "+e.Error())
				failed = true
				break
			}
			r.PagesFetched++
			raw := page.RawRecords
			// Fallback for injected readers written before RawRecords was introduced.
			if minimum := len(page.Markets) + len(page.Warnings); raw < minimum {
				raw = minimum
			}
			if raw > limit {
				r.StopReason = "invalid_catalog_page"
				r.Warnings = append(r.Warnings, "Gamma returned more records than requested; page withheld")
				failed = true
				break
			}
			r.RawRecords += raw
			r.InvalidRecords += len(page.Warnings)
			for _, w := range page.Warnings {
				r.Warnings = append(r.Warnings, w.Error())
			}
			for _, m := range page.Markets {
				if seen[m.ID] {
					r.DuplicateMarkets++
					continue
				}
				seen[m.ID] = true
				markets = append(markets, m)
			}
			offset += raw
			next := offset
			r.NextOffset = &next
			if raw < limit {
				r.StopReason = "short_page"
				break
			}
			if len(markets) >= o.maxMarkets {
				r.StopReason = "market_limit"
				break
			}
		}
		r.Warnings = append(r.Warnings, "Offsets count raw Gamma records, including filtered/invalid rows. Offset pagination can shift during a live scan; duplicates are omitted but coverage is not guaranteed.", "Next offset covers catalog reads only. Failed or budget-limited books must be retried by market ID. A bounded scan does not establish full-catalog absence of opportunities.")
	}

	captured := []snapshot{}
	for _, m := range markets {
		s := snapshot{market: m}
		s.status, s.reason = completeset.ValidateMarket(m)
		if s.status == "" {
			if r.GammaRequests+r.BookRequests+2 > o.maxRequests {
				s.status, s.reason = "request_budget_skipped", "Remaining request budget cannot cover both outcome books"
				r.RequestBudgetExhausted = true
			} else if e := ctx.Err(); e != nil {
				s.status, s.reason = "book_unavailable", e.Error()
				failed = true
			} else {
				r.BookRequests += 2
				y, n, _ := m.YesNoOutcomes()
				var ey, en error
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); s.y, ey = books.FetchOrderBook(ctx, y.TokenID) }()
				go func() { defer wg.Done(); s.n, en = books.FetchOrderBook(ctx, n.TokenID) }()
				wg.Wait()
				if ey != nil || en != nil {
					s.status = "book_unavailable"
					s.reason = fmt.Sprintf("YES request: %v; NO request: %v", ey, en)
					failed = true
				}
			}
		}
		captured = append(captured, s)
	}

	// One optional retry per market, under the same request budget. A newer local
	// receipt alone never makes an unchanged exchange timestamp fresh.
	if o.refreshStale {
		for i := range captured {
			s := &captured[i]
			if s.status != "" {
				continue
			}
			value, _ := assessSnapshot(*s, o, time.Now().UTC())
			if value.Status != "stale_or_invalid_snapshot" && value.Status != "snapshot_skew" {
				continue
			}
			if r.RefreshAttempts >= o.maxRefreshes || ctx.Err() != nil {
				break
			}
			if r.GammaRequests+r.BookRequests+2 > o.maxRequests {
				r.RequestBudgetExhausted = true
				break
			}
			s.beforeRefresh = value.Status
			s.refreshes = 1
			r.RefreshAttempts++
			r.BookRequests += 2
			y, n, _ := s.market.YesNoOutcomes()
			var ey, en error
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); s.y, ey = books.FetchOrderBook(ctx, y.TokenID) }()
			go func() { defer wg.Done(); s.n, en = books.FetchOrderBook(ctx, n.TokenID) }()
			wg.Wait()
			if ey != nil || en != nil {
				s.status = "book_unavailable"
				s.reason = fmt.Sprintf("Refresh YES: %v; NO: %v", ey, en)
				failed = true
			}
		}
	}
	r.CompletedAt = time.Now().UTC()
	// Re-evaluate every row at the final time, including refreshed rows. Never
	// carry forward an earlier positive result that aged during later requests.
	for _, s := range captured {
		value, e := assessSnapshot(s, o, r.CompletedAt)
		if e != nil {
			value.Status, value.Reason = "invalid_quote", e.Error()
			failed = true
		}
		if s.status != "" {
			value.Status, value.Reason = s.status, s.reason
		}
		baselineOptions := o
		baselineOptions.depthLevels = 1
		baseline, baselineError := assessSnapshot(s, baselineOptions, r.CompletedAt)
		if selectedDepth(o) > 1 {
			value.BestAskStatus, value.BestAskQuantity, value.BestAskDifference = baseline.Status, baseline.Quantity, baseline.EstimatedDifference
			if baselineError != nil {
				value.BestAskStatus = "invalid_quote"
			}
		}
		if baselineError == nil && baseline.EstimatedDifference != "" {
			r.BestAskPriced++
		}
		if value.EstimatedDifference != "" && baseline.EstimatedDifference == "" {
			r.AdditionalDepthPriced++
		}
		value.RefreshAttempts, value.StatusBeforeRefresh = s.refreshes, s.beforeRefresh
		if s.refreshes > 0 && value.EstimatedDifference != "" {
			r.RefreshedPriced++
		}
		r.Counts[value.Status]++
		r.Results = append(r.Results, value)
	}

	rankAndSummarize(&r)
	r.Incomplete = failed || r.InvalidRecords > 0 || r.RequestBudgetExhausted
	r.Warnings = append(r.Warnings, "Refreshes are bounded and preserve the exchange-age gate; refreshing local receipt does not establish freshness. Auto sizing chooses gross size, not verified net inventory. Ranked differences use documented collateral fees and are normalized per gross pair when sizes vary. Legacy token-fee values are stress comparisons only.", "Depth is bounded by maximum_ask_levels_per_side; default 1 uses only best asks. Same-snapshot best-ask coverage uses the same sizing settings and final evaluation time, with no extra requests. Both CLOB size and cumulative Gamma minimum notional checks are enforced conservatively.", "Fees use explicit Gamma metadata, exponent 1 only, rounded upward per consumed price level, which can contain multiple actual fills. Cash-fee and token-deduction treatments are estimates; actual fill-level rounding and net inventory must be verified.", "Rule flags only flag wording; absence is not proof that exceptions or clarifications do not exist. Complete-set merge eligibility and post-resolution payout rules are unverified.", "Quotes can move and either leg may fail to fill. Collateral parity, conversion, funding, transaction and redemption costs are excluded. No guaranteed profit.")
	if o.reportPath != "" {
		if e := saveReport(o.reportPath, r); e != nil {
			return fmt.Errorf("save report: %w", e)
		}
	}
	var e error
	if o.format == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		e = enc.Encode(r)
	} else {
		e = render(out, r)
	}
	if e != nil {
		return e
	}
	if failed {
		return fmt.Errorf("some quote requests/validation failed; partial results retained")
	}
	return nil
}
func clean(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, s)), " ")
}
func render(out io.Writer, r report) error {
	var b strings.Builder
	fmt.Fprintln(&b, "Polymarket YES + NO — read-only conditional cost scan")
	fmt.Fprintln(&b, r.Note)
	fmt.Fprintf(&b, "Summary: %d priced; %d skipped; %d unavailable; %d positive candidates (manual review required).\nRequests: %d Gamma + %d books / %d limit | pages: %d / %d | stop: %s\n", r.Summary.Priced, r.Summary.Skipped, r.Summary.Unavailable, r.Summary.Positive, r.GammaRequests, r.BookRequests, r.RequestLimit, r.PagesFetched, r.PageLimit, r.StopReason)
	if r.AutomaticSizing {
		fmt.Fprintf(&b, "Automatic sizing: smallest feasible whole-share quantity, cap %d per side.\n", r.MaximumAutoQuantity)
	}
	if r.RefreshEnabled {
		fmt.Fprintf(&b, "Stale-book refreshes: %d / %d markets; %d priced after refresh.\n", r.RefreshAttempts, r.RefreshLimit, r.RefreshedPriced)
	}
	if r.ResumedFrom != "" {
		fmt.Fprintf(&b, "Continued from offset %d using %s\n", r.Offset, clean(r.ResumedFrom))
	}
	if r.RequestBudgetExhausted {
		fmt.Fprintln(&b, "Request budget exhausted; some catalog or outcome requests were withheld.")
	}
	fmt.Fprintf(&b, "Ask-level bound per side: %d | same-snapshot best-ask priced: %d | additional depth-priced: %d\n", r.DepthLevels, r.BestAskPriced, r.AdditionalDepthPriced)
	top := r.DisplayTop
	if top <= 0 || top > len(r.Results) {
		top = len(r.Results)
	}
	for _, v := range r.Results[:top] {
		fmt.Fprintf(&b, "\n%s [ID %s] — %s\n  Gross shares per side: %d | whole pairs at best asks: %d\n", clean(v.Question), clean(v.MarketID), v.Status, v.Quantity, v.Available)
		if v.YesAsk != nil && v.NoAsk != nil {
			fmt.Fprintf(&b, "  YES ask: %s x %s | NO ask: %s x %s\n", v.YesAsk.Price.String(), v.YesAsk.Size.String(), v.NoAsk.Price.String(), v.NoAsk.Size.String())
		}
		if v.DepthLevels > 1 {
			fmt.Fprintf(&b, "  Whole pairs within %d ask levels: %d\n", v.DepthLevels, v.DepthAvailable)
			if v.YesDepth != nil && v.NoDepth != nil {
				fmt.Fprintf(&b, "  Weighted average YES: %s (%d levels) | NO: %s (%d levels)\n", v.YesDepth.WeightedAverage, len(v.YesDepth.Fills), v.NoDepth.WeightedAverage, len(v.NoDepth.Fills))
			}
		}
		if v.Premium != "" {
			fmt.Fprintln(&b, "  Gross premium (collateral units):", v.Premium)
		}
		if v.TotalEstimate != "" {
			fmt.Fprintf(&b, "  Cash-fee estimate: %s | total estimate: %s\n  Conditional benchmark: %s | cash-fee difference: %s\n  Legacy token-fee stress inventory: %s balanced shares | difference: %s\n  Primary documented-fee difference: %s (NOT guaranteed profit)\n", v.FeeEstimate, v.TotalEstimate, v.ConditionalBenchmark, v.CashFeeDifference, v.NetBalancedShares, v.ShareFeeDifference, v.EstimatedDifference)
		}
		if v.DifferencePerGrossPair != "" {
			fmt.Fprintln(&b, "  Estimated difference per gross pair:", v.DifferencePerGrossPair)
		}
		if v.Sizing != nil {
			fmt.Fprintln(&b, "  Size selection:", clean(v.Sizing.Reason))
		}
		if v.RefreshAttempts > 0 {
			fmt.Fprintf(&b, "  Refreshed once; previous status: %s\n", v.StatusBeforeRefresh)
		}
		if len(v.RuleFlags) > 0 {
			fmt.Fprintln(&b, "  Exception wording needs review:", strings.Join(v.RuleFlags, ", "))
		}
		fmt.Fprintln(&b, "  Reason:", clean(v.Reason))
	}
	fmt.Fprintf(&b, "\n%d markets evaluated; %d invalid Gamma records skipped. No verified arbitrage conclusion.\n", len(r.Results), r.InvalidRecords)
	if top < len(r.Results) {
		fmt.Fprintf(&b, "Detailed rows shown: %d of %d, ranked by estimated difference per gross pair; JSON/report retains all rows.\n", top, len(r.Results))
	}
	if r.SavedReport != "" {
		fmt.Fprintln(&b, "Saved JSON report:", clean(r.SavedReport))
	}
	if r.NextOffset != nil {
		fmt.Fprintf(&b, "Next offset hint: %d\n", *r.NextOffset)
	}
	for _, w := range r.Warnings {
		fmt.Fprintln(&b, "Note:", clean(w))
	}
	fmt.Fprintln(&b, "Use -format json for rules, fees, identities and complete timestamped books.")
	_, e := io.WriteString(out, b.String())
	return e
}
