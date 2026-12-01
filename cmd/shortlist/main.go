// Shortlist collects public rules for explicitly selected candidate pairs.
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

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/shortlist"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e := run(ctx, os.Args[1:], os.Stdout, os.Stderr); e != nil {
		fmt.Fprintln(os.Stderr, "shortlist:", e)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	f := flag.NewFlagSet("shortlist", flag.ContinueOnError)
	f.SetOutput(errOut)
	path := f.String("candidates", "data/shortlist-pairs.json", "explicit bounded candidate manifest")
	family := f.String("family", "", "restrict to one exact family")
	pairID := f.String("pair-id", "", "restrict to one exact pair ID")
	format := f.String("format", "text", "text or json")
	pages := f.Int("clarification-pages", 3, "maximum 100-record pages per clarification filter (1..5)")
	timeout := f.Duration("timeout", 2*time.Minute, "overall read-only collection timeout")
	if e := f.Parse(args); e != nil {
		if e == flag.ErrHelp {
			return nil
		}
		return e
	}
	if f.NArg() != 0 || (*format != "text" && *format != "json") || *timeout <= 0 || *pages < 1 || *pages > 5 {
		return fmt.Errorf("invalid arguments, format, pages or timeout")
	}
	file, e := os.Open(*path)
	if e != nil {
		return e
	}
	defer file.Close()
	cfg, e := shortlist.Read(file)
	if e != nil {
		return e
	}
	selected := []shortlist.Pair{}
	for _, p := range cfg.Pairs {
		if (*family == "" || p.Family == *family) && (*pairID == "" || p.ID == *pairID) {
			selected = append(selected, p)
		}
	}
	if len(selected) == 0 {
		return fmt.Errorf("no configured pairs match filters")
	}
	cfg.Pairs = selected
	cfg.Scope += fmt.Sprintf(" Selected %d pair(s); family=%q, pair-id=%q.", len(selected), *family, *pairID)
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	report, e := shortlist.Collect(ctx, cfg, shortlist.NewServices(), *pages)
	if e != nil {
		return e
	}
	if *format == "json" {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if e := encoder.Encode(report); e != nil {
			return e
		}
	} else {
		if e := printReport(out, report); e != nil {
			return e
		}
	}
	for _, r := range report.Results {
		if len(r.Errors) > 0 {
			return fmt.Errorf("one or more evidence collections incomplete; see report")
		}
	}
	return nil
}
func printReport(out io.Writer, r shortlist.Report) error {
	if _, e := fmt.Fprintln(out, "Rules-first shortlist — MANUAL REVIEW ONLY\n"+r.Note+"\nScope: "+r.Scope); e != nil {
		return e
	}
	for _, x := range r.Results {
		if _, e := fmt.Fprintf(out, "\n%d. %s [%s] — %s\n  Polymarket %s | Kalshi %s | assumed YES relation: %s\n  Review dimensions: %d aligned, %d conflicting, %d unresolved\n  Evidence fingerprint: %s\n", x.Rank, x.Pair.ID, x.Pair.Family, x.Status, x.Pair.PolymarketID, x.Pair.KalshiTicker, x.Pair.Relation, x.Aligned, x.Conflicts, x.Unresolved, x.Fingerprint); e != nil {
			return e
		}
		for _, c := range x.Checks {
			if _, e := fmt.Fprintf(out, "  %s — %s: %s\n", c.Dimension, c.Verdict, c.Reason); e != nil {
				return e
			}
		}
		for _, e := range x.Errors {
			if _, err := fmt.Fprintln(out, "  Collection error:", e); err != nil {
				return err
			}
		}
		for _, w := range x.Warnings {
			if _, e := fmt.Fprintln(out, "  Warning:", w); e != nil {
				return e
			}
		}
	}
	_, e := fmt.Fprintln(out, "\nUse -format json for full rule snapshots, clarification records, reference text and hashes. No pricing, approval, registry updates or trading.")
	return e
}
