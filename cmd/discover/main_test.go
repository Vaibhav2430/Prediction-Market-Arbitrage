package main

import (
	"bytes"
	"context"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/discovery"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
	"strings"
	"testing"
)

func TestInvalidDiscoveryFlags(t *testing.T) {
	for _, args := range [][]string{{"-pages", "0"}, {"-top", "11"}, {"-format", "yaml"}, {"-horizon", "3000h"}, {"-timeout", "0"}, {"unexpected"}} {
		if e := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); e == nil {
			t.Fatal("invalid args accepted")
		}
	}
}
func TestEmptyReportDoesNotClaimAbsenceOrEquivalence(t *testing.T) {
	var b bytes.Buffer
	if e := printReport(&b, discovery.Report{}, true); e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"NEEDS MANUAL REVIEW", "bounded sample", "No saved shortlist/registry changes", "Scan only"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal("missing limit", s)
		}
	}
}

func TestSettlementCountersRemainSeparateFromUnknowns(t *testing.T) {
	var b bytes.Buffer
	r := discovery.Report{Samples: []discovery.Sample{{Filters: matching.FilterStats{SettlementScreened: 3, SettlementConflicts: 1, SettlementUnresolved: 2}}}, Queue: []discovery.Candidate{{Comparison: matching.Candidate{Settlement: &matching.SettlementScreen{Status: "needs_manual_settlement_review", Matches: 1, Unknown: 3}}}}}
	if err := printReport(&b, r, true); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"3 screened; 1 known conflicts excluded; 2 retained with unresolved rules", "1 documented matches, 3 unresolved", "pricing blocked pending full manual review"} {
		if !strings.Contains(b.String(), want) {
			t.Fatal(b.String())
		}
	}
}
