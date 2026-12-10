package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/discovery"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/shortlist"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e := run(ctx, os.Args[1:], os.Stdout, os.Stderr); e != nil {
		fmt.Fprintln(os.Stderr, "discover:", e)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	f := flag.NewFlagSet("discover", flag.ContinueOnError)
	f.SetOutput(errOut)
	profiles := f.String("profiles", "data/discovery-families.json", "bounded topic/series profiles")
	tracked := f.String("tracked", "data/shortlist-pairs.json", "existing research pairs to omit from new queue")
	family := f.String("family", "", "restrict to an exact family or profile ID")
	format := f.String("format", "text", "text or json")
	scanOnly := f.Bool("scan-only", false, "skip detailed evidence collection for queued candidates")
	o := discovery.Options{}
	f.BoolVar(&o.ExactRules, "rules-exact", true, "match documented ordinary rule fields without text similarity; unknowns never imply agreement")
	f.IntVar(&o.Pages, "pages", 1, "pages per search/series (1..3)")
	f.IntVar(&o.PageSize, "page-size", 100, "Kalshi records per page (1..100)")
	f.IntVar(&o.Events, "events", 5, "Polymarket events per page (1..10)")
	f.IntVar(&o.MaxMarkets, "max-markets", 200, "retained markets per venue/profile (1..500)")
	f.IntVar(&o.Top, "top", 5, "new candidates to collect (1..10)")
	f.Float64Var(&o.Threshold, "min-score", .45, "text overlap threshold in legacy -rules-exact=false mode, not confidence")
	f.DurationVar(&o.Horizon, "horizon", 30*24*time.Hour, "upcoming reported-deadline window (maximum 2160h)")
	timeout := f.Duration("timeout", 3*time.Minute, "overall discovery and evidence timeout")
	if e := f.Parse(args); e != nil {
		if e == flag.ErrHelp {
			return nil
		}
		return e
	}
	o.Now = time.Now().UTC()
	if f.NArg() != 0 || (*format != "text" && *format != "json") || *timeout <= 0 {
		return fmt.Errorf("invalid arguments, format or timeout")
	}
	if e := o.Validate(); e != nil {
		return e
	}
	file, e := os.Open(*profiles)
	if e != nil {
		return e
	}
	cfg, e := discovery.Read(file)
	file.Close()
	if e != nil {
		return e
	}
	if *family != "" {
		selected := []discovery.Profile{}
		for _, p := range cfg.Profiles {
			if p.ID == *family || p.Family == *family {
				selected = append(selected, p)
			}
		}
		if len(selected) == 0 {
			return fmt.Errorf("no discovery profile matches family")
		}
		cfg.Profiles = selected
	}
	file, e = os.Open(*tracked)
	if e != nil {
		return e
	}
	existing, e := shortlist.Read(file)
	file.Close()
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	r, e := discovery.Discover(ctx, cfg, existing, polymarket.NewClient(), kalshi.NewClient(), o)
	if e != nil {
		return e
	}
	failed := false
	for _, s := range r.Samples {
		if len(s.Errors) > 0 {
			failed = true
		}
	}
	if !*scanOnly && r.Draft != nil {
		evidence, e := shortlist.Collect(ctx, *r.Draft, shortlist.NewServices(), 3)
		r.Evidence = &evidence
		if e != nil {
			return e
		}
		for _, x := range evidence.Results {
			if len(x.Errors) > 0 {
				failed = true
				r.Incomplete = true
			}
		}
	}
	if *format == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		e = enc.Encode(r)
	} else {
		e = printReport(out, r, *scanOnly)
	}
	if e != nil {
		return e
	}
	if failed {
		return fmt.Errorf("one or more requests failed; partial results retained in report")
	}
	return nil
}
func printReport(out io.Writer, r discovery.Report, scanOnly bool) error {
	if _, e := fmt.Fprintf(out, "Bounded candidate discovery — NEEDS MANUAL REVIEW\n%s\nReported-deadline window: %s to %s\n", r.Note, r.WindowStart.Format(time.RFC3339), r.WindowEnd.Format(time.RFC3339)); e != nil {
		return e
	}
	for _, s := range r.Samples {
		if _, e := fmt.Fprintf(out, "\n%s [%s]: %d Polymarket / %d Kalshi markets\n  %d cross-pairs screened; %d recognized conflicts; %d already tracked; %d survivors\n", s.Profile.ID, s.Profile.Family, s.PolymarketMarkets, s.KalshiMarkets, s.Filters.ComparedPairs, s.Filters.RejectedPairs, s.Filters.TrackedPairs, s.SurvivingPairs); e != nil {
			return e
		}
		if r.ExactRules {
			if _, e := fmt.Fprintf(out, "  Rule fields: %d compared; %d known conflicts; %d unresolved ordinary pairs; %d ordinary matches requiring manual rule review.\n", s.Filters.RuleCompared, s.Filters.RuleConflicts, s.Filters.RuleUnresolved, s.Filters.RuleSurvivors); e != nil {
				return e
			}
		}
		if _, e := fmt.Fprintf(out, "  Omitted: %d non-YES/NO markets; %d unsupported family markets; %d missing or outside the reported-deadline window\n", s.NonYesNo, s.Unsupported, s.OutsideWindow); e != nil {
			return e
		}
		if _, e := fmt.Fprintf(out, "  Settlement (retained candidates): %d screened; %d known conflicts excluded; %d retained with unresolved rules.\n", s.Filters.SettlementScreened, s.Filters.SettlementConflicts, s.Filters.SettlementUnresolved); e != nil {
			return e
		}
		if s.Profile.Family == "sports_game" {
			if _, e := fmt.Fprintf(out, "  NBA: %d cross-pairs share parsed teams and original date; game identity and payout mapping still require review.\n", s.Filters.NBAIdentityPairs); e != nil {
				return e
			}
		}
		for _, w := range s.Warnings {
			if _, e := fmt.Fprintln(out, "  Coverage:", w); e != nil {
				return e
			}
		}
		for _, x := range s.Errors {
			if _, e := fmt.Fprintln(out, "  Request error:", x); e != nil {
				return e
			}
		}
	}
	if _, e := fmt.Fprintf(out, "\nNew review queue: %d (all needs_review; outcome mapping is an assumption)\n", len(r.Queue)); e != nil {
		return e
	}
	for i, c := range r.Queue {
		if _, e := fmt.Fprintf(out, "%d. %s | %s | %d unparsed details\n   %s\n   %s\n", i+1, c.Pair.PolymarketID, c.Pair.KalshiTicker, c.UnknownDetails, c.Comparison.Polymarket.Title, c.Comparison.Kalshi.Title); e != nil {
			return e
		}
	}
	for _, c := range r.Queue {
		if rule := c.Comparison.Rules; rule != nil {
			if _, e := fmt.Fprintf(out, "   Rule fields: %s | %d documented matches, %d unresolved fields | never pricing eligible.\n", rule.Status, rule.Matches, rule.Unknown); e != nil {
				return e
			}
		}
		if screen := c.Comparison.Settlement; screen != nil {
			if _, e := fmt.Fprintf(out, "   Settlement: %s | %d documented matches, %d unresolved dimensions | pricing blocked pending full manual review.\n", screen.Status, screen.Matches, screen.Unknown); e != nil {
				return e
			}
		}
		if c.Pair.NBAMapping != nil {
			m := c.Pair.NBAMapping
			if _, e := fmt.Fprintf(out, "   NBA mapping hypothesis: Polymarket %s [%s] -> Kalshi YES; %s [%s] -> Kalshi NO. No-result payouts require review.\n", m.SelectedLabel, m.SelectedAsset, m.OpponentLabel, m.OpponentAsset); e != nil {
				return e
			}
		}
	}
	if len(r.Queue) == 0 {
		if _, e := fmt.Fprintln(out, "No new candidates in this bounded sample; this does not establish that no equivalent pairs exist."); e != nil {
			return e
		}
	}
	if r.Evidence != nil {
		for _, x := range r.Evidence.Results {
			if _, e := fmt.Fprintf(out, "Evidence %s: %s\n", x.Pair.ID, x.Status); e != nil {
				return e
			}
		}
	} else if scanOnly {
		if _, e := fmt.Fprintln(out, "Scan only: detailed evidence was not collected."); e != nil {
			return e
		}
	}
	_, e := fmt.Fprintln(out, "Use -format json for rejection examples, parsed facts, continuation cursors, draft shortlist and collected rules. No saved shortlist/registry changes, prices or trading.")
	return e
}
