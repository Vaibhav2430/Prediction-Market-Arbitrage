package discovery

import (
	"context"
	"strings"
	"testing"
)

func TestExactRulesDiscoveryIgnoresWordSimilarityAndPreservesGate(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	o.ExactRules = true
	o.Threshold = 1
	rules := "If the change in total nonfarm payroll employment, seasonally adjusted, is above 125000 as reported by the Bureau of Labor Statistics Monthly Employment Situation Report for December 2026, then Yes."
	g.page.Markets[0].Question = "Monthly release outcome?"
	g.page.Markets[0].Description = rules
	k.page.Markets[0].Title = "Domestic employment statistic?"
	k.page.Markets[0].RulesPrimary = rules
	report, err := Discover(context.Background(), cfg, tracked, g, k, o)
	if err != nil || len(report.Queue) != 1 || report.Draft == nil || !report.ExactRules || report.Mode != "read_only_bounded_rule_discovery" {
		t.Fatalf("queue=%d err=%v", len(report.Queue), err)
	}
	pair := report.Queue[0]
	if pair.Comparison.Rules.PricingEligible || pair.Comparison.Rules.OrdinaryMissing != 0 || pair.Pair.Review != nil || pair.Comparison.Similarity != 0 {
		t.Fatal("rule queue bypassed manual gate")
	}
	if report.Samples[0].Filters.TextCandidates != 0 || report.Samples[0].Filters.RuleSurvivors != 1 {
		t.Fatal("word matching was applied")
	}
	if pair.Pair.EventIDs[0] != "55" {
		t.Fatal("lost provenance")
	}
}
func TestExactRulesDiscoverySeparatesConflictsFromUnknowns(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	o.ExactRules = true
	rules := "If the change in total nonfarm payroll employment, seasonally adjusted, is above 125000 as reported by the Bureau of Labor Statistics Monthly Employment Situation Report for December 2026, then Yes."
	g.page.Markets[0].Question = "Will jobs be at least 125000?"
	g.page.Markets[0].Description = strings.ReplaceAll(rules, "above 125000", "at least 125000")
	k.page.Markets[0].Title = "Monthly release?"
	k.page.Markets[0].RulesPrimary = rules
	report, err := Discover(context.Background(), cfg, tracked, g, k, o)
	if err != nil || len(report.Queue) != 0 || report.Samples[0].Filters.RuleConflicts != 1 || report.Samples[0].Filters.RuleUnresolved != 0 {
		t.Fatal("boundary conflict not excluded", err)
	}
	g.page.Markets[0].Question = "Monthly release?"
	g.page.Markets[0].Description = ""
	report, err = Discover(context.Background(), cfg, tracked, g, k, o)
	if err != nil || len(report.Queue) != 0 || report.Samples[0].Filters.RuleUnresolved != 1 || report.Samples[0].Filters.RuleConflicts != 0 {
		t.Fatal("unknowns became matches or conflicts", err)
	}
}
