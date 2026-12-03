package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/registry"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/settlement"
)

func runNBA(ctx context.Context, path string, offline bool, format string, timeout time.Duration, out io.Writer) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	research, e := settlement.ReadNBAResearch(f)
	f.Close()
	if e != nil {
		return e
	}
	r, e := settlement.Assess(research.Model, research.Binding())
	if e != nil {
		return e
	}
	if !offline {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		pm, e := polymarket.NewClient().FetchMarket(ctx, research.Polymarket.ID)
		if e != nil {
			return fmt.Errorf("NBA current Polymarket rules could not be verified: %w", e)
		}
		km, e := kalshi.NewClient().FetchMarket(ctx, research.Kalshi.ID)
		if e != nil {
			return fmt.Errorf("NBA current Kalshi rules could not be verified: %w", e)
		}
		pc, ok := matching.FromNBAPolymarket(pm)
		kc, kok := matching.FromNBAKalshi(km)
		if !ok || !kok {
			return fmt.Errorf("NBA current game/mapping unsupported; saved scenario table withheld")
		}
		pc = matching.OrientNBAPolymarket(pc, kc.NBA.Winner)
		var currentTerms *settlement.NBATerms
		if research.Terms != nil {
			sources, err := kalshi.NewClient().FetchRuleSources(ctx, km.EventTicker)
			if err != nil {
				return fmt.Errorf("NBA linked terms identity could not be verified; table withheld: %w", err)
			}
			document, err := registry.NewTermsClient().Read(ctx, sources.TermsURL)
			if err != nil {
				return fmt.Errorf("NBA current linked terms could not be verified; table withheld: %w", err)
			}
			sum := sha256.Sum256(document)
			t := *research.Terms
			t.URL, t.SHA256 = sources.TermsURL, hex.EncodeToString(sum[:])
			currentTerms = &t
		}
		r = checkNBARules(r, pc, kc, currentTerms)
	}
	r.Notes = append(r.Notes, research.Notes...)
	if format == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	return renderNBA(out, r)
}
func renderNBA(out io.Writer, r settlement.Report) error {
	var buf strings.Builder
	fmt.Fprintf(&buf, "NBA settlement research — %s\nPair: %s | mode: %s\n", clean(r.Status), clean(r.PairID), clean(r.Mode))
	if r.NBAMapping != nil {
		fmt.Fprintf(&buf, "Mapped outcome: Polymarket %s -> Kalshi YES; opponent %s -> ordinary-result Kalshi NO hypothesis.\n", clean(r.NBAMapping.SelectedLabel), clean(r.NBAMapping.OpponentLabel))
	}
	for _, c := range r.Cases {
		fmt.Fprintf(&buf, "\n%s — %s\n  %s\n", clean(c.ID), clean(c.Status), clean(c.Description))
		for _, side := range []struct {
			name string
			p    *settlement.PayoutPair
		}{{"Polymarket", c.PolymarketPayouts}, {"Kalshi", c.KalshiPayouts}} {
			if side.p == nil {
				fmt.Fprintf(&buf, "  %s selected/other payouts: unresolved\n", side.name)
			} else {
				fmt.Fprintf(&buf, "  %s selected/other payouts: $%s / $%s\n", side.name, clean(side.p.Selected), clean(side.p.Other))
			}
		}
		if c.FirstPayout != "" {
			fmt.Fprintf(&buf, "  %s: $%s | %s: $%s\n", clean(c.FirstPackage), c.FirstPayout, clean(c.SecondPackage), c.SecondPayout)
		} else {
			fmt.Fprintln(&buf, "  Package payouts unresolved; no fair price is assumed.")
		}
		for _, reason := range c.Reasons {
			fmt.Fprintln(&buf, "  Reason:", clean(reason))
		}
	}
	fmt.Fprintf(&buf, "\n%d aligned, %d conflicting, %d unresolved modeled cases; %d missing categories.\n", r.Aligned, r.Conflicts, r.Unresolved, len(r.MissingCategories))
	if r.PayoutFloorKnown {
		fmt.Fprintf(&buf, "Minimum across documented cases: $%s / $%s; manually specified research only.\n", r.FirstMinimum, r.SecondMinimum)
	} else {
		fmt.Fprintln(&buf, "Overall modeled payout floor: unknown.")
	}
	for _, note := range r.Notes {
		fmt.Fprintln(&buf, "Note:", clean(note))
	}
	fmt.Fprintln(&buf, "No registry approval, prices, profit calculation or trading. Use -format json for bound evidence excerpts.")
	_, e := io.WriteString(out, buf.String())
	return e
}

func checkNBARules(r settlement.Report, p, k matching.Contract, terms ...*settlement.NBATerms) settlement.Report {
	var t *settlement.NBATerms
	if len(terms) > 0 {
		t = terms[0]
	}
	r.CurrentRulesFingerprint = settlement.NBAFingerprint(p, k, t)
	r.Mode = "live_api_rules_check"
	if t != nil {
		r.Mode = "live_api_and_terms_check"
	}
	if r.CurrentRulesFingerprint != r.RulesFingerprint {
		r.Status = "rules_changed"
		r.Cases = nil
		r.PayoutFloorKnown = false
		r.FirstMinimum = ""
		r.SecondMinimum = ""
		r.Aligned = 0
		r.Conflicts = 0
		r.Unresolved = 0
		r.Notes = append(r.Notes, "Saved NBA rule model is stale; scenario table withheld. Recapture and review current wording and assets.")
	}
	return r
}
