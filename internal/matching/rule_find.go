package matching

import (
	"context"
	"sort"
)

// findRules bypasses lexical similarity. A queue entry requires all mandatory
// ordinary fields to be documented and equal, with no known policy conflict.
// Unknown policy fields are retained for manual review, never priced/approved.
func findRules(ctx context.Context, poly, kal []Contract, o Options) ([]Candidate, int, FilterStats, error) {
	stats := FilterStats{RejectionReasons: map[string]int{}, RejectionExamples: []Rejection{}}
	pa, ka := make([]RuleSpec, len(poly)), make([]RuleSpec, len(kal))
	for i, c := range poly {
		if err := ctx.Err(); err != nil {
			return nil, 0, stats, err
		}
		pa[i] = DescribeRules(c)
	}
	for i, c := range kal {
		if err := ctx.Err(); err != nil {
			return nil, 0, stats, err
		}
		ka[i] = DescribeRules(c)
	}
	best := []Candidate{}
	total := 0
	for i, p := range poly {
		for j, k := range kal {
			if err := ctx.Err(); err != nil {
				return nil, 0, stats, err
			}
			stats.ComparedPairs++
			if o.TrackedPairs[PairKey(p.ID, k.ID)] {
				stats.TrackedPairs++
				continue
			}
			comparison := CompareRuleSpecs(pa[i], ka[j])
			stats.RuleCompared++
			if comparison.Conflicts > 0 {
				stats.RuleConflicts++
				stats.RejectedPairs++
				for _, check := range comparison.Checks {
					if check.Status == "known_conflict" {
						stats.RejectionReasons["rule_"+check.Dimension]++
					}
				}
				if len(stats.RuleExamples) < 20 {
					stats.RuleExamples = append(stats.RuleExamples, comparison)
				}
				continue
			}
			if comparison.OrdinaryMissing > 0 {
				stats.RuleUnresolved++
				if len(stats.RuleUnresolvedExamples) < 20 {
					stats.RuleUnresolvedExamples = append(stats.RuleUnresolvedExamples, comparison)
				}
				continue
			}
			total++
			stats.RuleSurvivors++
			screen := ScreenSettlement(p, k)
			stats.SettlementScreened++
			if screen.Unknown > 0 {
				stats.SettlementUnresolved++
			}
			candidate := Candidate{Rules: &comparison, Settlement: &screen, Status: "needs_review", SharedTerms: []string{},
				Polymarket: p, Kalshi: k, PolymarketFacts: Extract(p), KalshiFacts: Extract(k), Warnings: []string{"Rule-field matching is not contract equivalence. All linked terms, notices and exceptional payout scenarios require manual review; pricing is ineligible."}}
			best = append(best, candidate)
			sort.SliceStable(best, func(i, j int) bool { return better(best[i], best[j]) })
			if len(best) > o.Top {
				best = best[:o.Top]
			}
		}
	}
	return best, total, stats, ctx.Err()
}
