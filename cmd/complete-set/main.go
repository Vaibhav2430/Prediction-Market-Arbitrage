// complete-set scans one bounded public Polymarket page without credentials.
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
	id, format               string
	limit, offset            int
	quantity                 int64
	timeout, maxAge, maxSkew time.Duration
}
type report struct {
	Mode           string               `json:"mode"`
	CompletedAt    time.Time            `json:"completed_at"`
	Limit          int                  `json:"page_limit"`
	Offset         int                  `json:"page_offset"`
	NextOffset     *int                 `json:"next_offset,omitempty"`
	Note           string               `json:"note"`
	Warnings       []string             `json:"warnings"`
	Results        []completeset.Result `json:"results"`
	Counts         map[string]int       `json:"status_counts"`
	InvalidRecords int                  `json:"invalid_records_skipped"`
	Incomplete     bool                 `json:"incomplete"`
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
	f.IntVar(&o.limit, "limit", 5, "one bounded catalog page, 1..20 records")
	f.IntVar(&o.offset, "offset", 0, "Gamma record offset, 0..1000000000")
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
	if f.NArg() != 0 || o.limit < 1 || o.limit > 20 || o.offset < 0 || o.offset > 1000000000 || o.quantity < 1 || o.quantity > 1000000 || o.timeout <= 0 || o.maxAge <= 0 || o.maxSkew <= 0 || (o.format != "text" && o.format != "json") || (o.id != "" && o.offset != 0) {
		return fmt.Errorf("invalid bounds, market selection, format or timeouts; see -help")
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
	r := report{Mode: "read_only_same_condition_complete_set_cost_scan", Limit: o.limit, Offset: o.offset, Warnings: []string{}, Results: []completeset.Result{}, Counts: map[string]int{}, Note: "Conditional cost research only, not executable or verified arbitrage. One YES and one NO of the same condition form a nominal 1-collateral benchmark only if net balances and the applicable merge/redemption path support it. No orders, credentials, balances or position operations."}
	var markets []models.Market
	if o.id != "" {
		m, e := gamma.FetchMarket(ctx, o.id)
		if e != nil {
			return e
		}
		if m.ID != o.id {
			return fmt.Errorf("Gamma identity mismatch")
		}
		markets = []models.Market{m}
	} else {
		page, e := gamma.FetchActiveMarkets(ctx, o.limit, o.offset)
		if e != nil {
			return e
		}
		markets = page.Markets
		r.InvalidRecords = len(page.Warnings)
		for _, w := range page.Warnings {
			r.Warnings = append(r.Warnings, w.Error())
		}
		next := o.offset + o.limit
		r.NextOffset = &next
		r.Warnings = append(r.Warnings, "Next offset is a continuation hint, not proof more markets exist. This is a bounded page, not a full-catalog search.")
	}
	type snapshot struct {
		market         models.Market
		y, n           models.TokenBook
		status, reason string
	}
	captured := []snapshot{}
	failed := false
	for _, m := range markets {
		s := snapshot{market: m}
		s.status, s.reason = completeset.ValidateMarket(m)
		if s.status == "" {
			if e := ctx.Err(); e != nil {
				s.status, s.reason = "book_unavailable", e.Error()
				failed = true
			} else {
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
	r.CompletedAt = time.Now().UTC()
	// All books are assessed at the same final time, so an early positive-looking
	// result cannot silently age while later catalog requests are processed.
	for _, s := range captured {
		value, e := completeset.Assess(s.market, s.y, s.n, o.quantity, r.CompletedAt, o.maxAge, o.maxSkew)
		if e != nil {
			value.Status, value.Reason = "invalid_quote", e.Error()
			failed = true
		}
		if s.status != "" {
			value.Status, value.Reason = s.status, s.reason
		}
		r.Counts[value.Status]++
		r.Results = append(r.Results, value)
	}
	r.Incomplete = failed || r.InvalidRecords > 0
	r.Warnings = append(r.Warnings, "Gross quantity and available size refer to top-of-book shares; deeper liquidity is not consumed. Both CLOB size and Gamma minimum notional checks are enforced conservatively.", "Fees use explicit Gamma metadata, exponent 1 only, rounded upward per leg. Cash-fee and token-deduction treatments are estimates; actual fill-level rounding and net inventory must be verified.", "Rule flags only flag wording; absence is not proof that exceptions or clarifications do not exist. Complete-set merge eligibility and post-resolution payout rules are unverified.", "Quotes can move and either leg may fail to fill. Collateral parity, conversion, funding, transaction and redemption costs are excluded. No guaranteed profit.")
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
	for _, v := range r.Results {
		fmt.Fprintf(&b, "\n%s [ID %s] — %s\n  Gross shares per side: %d | whole pairs at best asks: %d\n", clean(v.Question), clean(v.MarketID), v.Status, v.Quantity, v.Available)
		if v.YesAsk != nil && v.NoAsk != nil {
			fmt.Fprintf(&b, "  YES ask: %s x %s | NO ask: %s x %s\n", v.YesAsk.Price.String(), v.YesAsk.Size.String(), v.NoAsk.Price.String(), v.NoAsk.Size.String())
		}
		if v.Premium != "" {
			fmt.Fprintln(&b, "  Gross premium (collateral units):", v.Premium)
		}
		if v.TotalEstimate != "" {
			fmt.Fprintf(&b, "  Cash-fee estimate: %s | total estimate: %s\n  Conditional benchmark: %s | cash-fee difference: %s\n  Token-fee inventory estimate: %s balanced shares | difference: %s\n  Lower estimated difference: %s (NOT guaranteed profit)\n", v.FeeEstimate, v.TotalEstimate, v.ConditionalBenchmark, v.CashFeeDifference, v.NetBalancedShares, v.ShareFeeDifference, v.ConservativeDifference)
		}
		if len(v.RuleFlags) > 0 {
			fmt.Fprintln(&b, "  Exception wording needs review:", strings.Join(v.RuleFlags, ", "))
		}
		fmt.Fprintln(&b, "  Reason:", clean(v.Reason))
	}
	fmt.Fprintf(&b, "\n%d markets evaluated; %d invalid Gamma records skipped. No verified arbitrage conclusion.\n", len(r.Results), r.InvalidRecords)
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
