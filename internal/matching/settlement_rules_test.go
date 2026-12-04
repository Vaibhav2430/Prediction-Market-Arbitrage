package matching

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

const missingNext = "If no data for the specified month is released by the date the next month's data is scheduled to be released, this market will resolve based on data from the last available month."
const missingExpiry = "If no data is available at the Expiration Date at the Expiration time, then the market will resolve based on the last available month’s data."
const firstRevision = "Any revisions to the data after the first release will not count toward this market's resolution."
const expiryRevision = "Revisions to the Underlying made after Expiration will not be accounted for in determining the Expiration Value."

func TestSettlementScreenKnownDifferencesAndUnknowns(t *testing.T) {
	for _, tc := range []struct {
		name, p, k         string
		conflicts, matches int
	}{
		{"cancel_payout", "If the event is canceled, this market will resolve to 50-50.", "If the event is cancelled, this market will resolve to a fair price.", 1, 0},
		{"missing_window", missingNext, missingExpiry, 1, 0},
		{"missing_same", missingNext, missingNext, 0, 1},
		{"different_triggers", `If no statement is released by the end date of the next scheduled meeting, this market will resolve to the "No change" bracket.`, missingExpiry, 0, 0},
		{"revision_same", firstRevision, firstRevision, 0, 1},
		{"revision_cutoff_not_inclusion", firstRevision, expiryRevision, 0, 0},
		{"revision_explicit_inclusion", firstRevision, "Revisions before Expiration will be included.", 1, 0},
		{"missing_rule", missingNext, "", 0, 0},
		{"ambiguous", missingNext + " " + missingExpiry, missingNext, 0, 0},
		{"unsupported_exception", "If the event is canceled, this market will resolve to 50-50. Unless officials override it.", "If the event is canceled, this market will resolve to no.", 0, 0},
		{"example", "Example. If the event is canceled, this market will resolve to 50-50.", "If the event is canceled, this market will resolve to no.", 0, 0},
		{"negated", "It is not true that " + missingNext, missingNext, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ScreenSettlement(Contract{RulesPrimary: tc.p}, Contract{RulesPrimary: tc.k})
			if r.Conflicts != tc.conflicts || r.Matches != tc.matches || r.PricingEligible || r.Unknown < 1 {
				t.Fatalf("%+v", r)
			}
			if (r.Status == "blocked_known_conflict") != (tc.conflicts > 0) {
				t.Fatal(r)
			}
		})
	}
}
func TestSettlementScreenNeverUsesTitleOrTradingDeadline(t *testing.T) {
	p := Contract{Title: missingNext, Deadline: "2026-12-04T00:00:00Z"}
	k := Contract{Title: missingExpiry, Deadline: "2027-03-04T00:00:00Z"}
	r := ScreenSettlement(p, k)
	if r.Conflicts != 0 || r.Matches != 0 || r.Unknown != 4 {
		t.Fatal(r)
	}
}
func TestSettlementScreenFiltersBeforeQueueAndPrioritizesBeforeTopCap(t *testing.T) {
	p := Contract{ID: "1", Title: "Will Alice win the presidential election?", RulesPrimary: missingNext}
	ks := []Contract{}
	for i := 0; i < 60; i++ {
		ks = append(ks, Contract{ID: fmt.Sprint(i), Title: p.Title})
	}
	ks = append(ks, Contract{ID: "preferred", Title: "Alice presidential election result", RulesPrimary: missingNext})
	ks = append(ks, Contract{ID: "conflict", Title: p.Title, RulesPrimary: missingExpiry})
	c, total, stats, err := FindDetailed(context.Background(), []Contract{p}, ks, Options{Threshold: .2, Top: 1, RulesFirst: true, SettlementFirst: true})
	if err != nil || total != 61 || len(c) != 1 || c[0].Kalshi.ID != "preferred" || c[0].Status != "needs_review" || c[0].Settlement.PricingEligible || stats.SettlementConflicts != 1 || stats.RejectionReasons["settlement_missing_data_deadline"] != 1 || len(stats.SettlementExamples) != 1 {
		t.Fatal(c, total, stats, err)
	}
	check := stats.SettlementExamples[0].Screen.Checks[1]
	if !strings.Contains(strings.Join(check.PolymarketEvidence, " "), "next month") || len(check.KalshiEvidence) == 0 {
		t.Fatal(check)
	}
}

func TestAllNarrowMatchesStillCannotUnlockPricing(t *testing.T) {
	c := Contract{RulesPrimary: "If the event is canceled, this market will resolve to 50-50. " + missingNext + " " + firstRevision}
	r := ScreenSettlement(c, c)
	if r.Matches != 3 || r.Unknown != 1 || r.PricingEligible || r.Status != "needs_manual_settlement_review" {
		t.Fatal(r)
	}
}
