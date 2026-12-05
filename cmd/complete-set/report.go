package main

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
)

func rankAndSummarize(r *report) {
	// Decimal arithmetic avoids sorting negative estimates lexically or losing
	// small differences to floating-point conversion.
	sort.SliceStable(r.Results, func(i, j int) bool {
		a, aok := new(big.Rat).SetString(r.Results[i].EstimatedDifference)
		b, bok := new(big.Rat).SetString(r.Results[j].EstimatedDifference)
		if aok != bok {
			return aok
		}
		if aok {
			if r.Results[i].Quantity > 0 {
				a.Quo(a, big.NewRat(r.Results[i].Quantity, 1))
			}
			if r.Results[j].Quantity > 0 {
				b.Quo(b, big.NewRat(r.Results[j].Quantity, 1))
			}
		}
		if aok && a.Cmp(b) != 0 {
			return a.Cmp(b) > 0
		}
		return r.Results[i].MarketID < r.Results[j].MarketID
	})
	for i := range r.Results {
		v := &r.Results[i]
		if n, ok := new(big.Rat).SetString(v.EstimatedDifference); ok && v.Quantity > 0 {
			v.DifferencePerGrossPair = n.Quo(n, big.NewRat(v.Quantity, 1)).FloatString(12)
		}
	}
	r.Summary = summary{}
	for _, v := range r.Results {
		if v.EstimatedDifference != "" {
			r.Summary.Priced++
			if v.Status == "positive_candidate_needs_review" {
				r.Summary.Positive++
			}
			continue
		}
		switch v.Status {
		case "unsupported_identity", "market_not_ready", "negative_risk_unknown", "below_minimum", "insufficient_top_liquidity", "insufficient_depth_liquidity", "request_budget_skipped":
			r.Summary.Skipped++
		default:
			r.Summary.Unavailable++
		}
	}
}

// saveReport writes the same complete report as JSON stdout. Rename prevents a
// failed encode/write from truncating an existing report. Only an explicitly
// supplied path is written; intermediate files are private and cleaned up.
func saveReport(path string, r report) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".complete-set-*.json")
	if e != nil {
		return e
	}
	temp := f.Name()
	defer os.Remove(temp)
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if e = enc.Encode(r); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(temp, path); e != nil {
		return fmt.Errorf("replace report: %w", e)
	}
	return nil
}
