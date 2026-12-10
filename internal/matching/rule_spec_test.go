package matching

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func payrollContract(venue, id, title, predicate string) Contract {
	return Contract{Venue: venue, ID: id, Title: title, RulesPrimary: fmt.Sprintf("If the change in total nonfarm payroll employment, seasonally adjusted, is %s as reported by the Bureau of Labor Statistics Monthly Employment Situation Report for December 2026, then the market resolves to Yes.", predicate)}
}
func TestRuleSpecsPreserveInclusiveStrictSignedAndZeroBoundaries(t *testing.T) {
	p := payrollContract("polymarket", "p", "Will the US add at least 125k jobs in December?", "at least 125k")
	k := payrollContract("kalshi", "k", "Will jobs exceed 125000?", "above 125,000")
	a, b := DescribeRules(p), DescribeRules(k)
	if a.Fields["lower_threshold"].Value != "125000" || a.Fields["comparator"].Value != "gte" || b.Fields["comparator"].Value != "gt" {
		t.Fatal(a, b)
	}
	if CompareRuleSpecs(a, b).Conflicts == 0 {
		t.Fatal("inclusive/strict boundary accepted")
	}
	p = payrollContract("polymarket", "p", "Will the US lose jobs in December?", "reported")
	// Actual Poly rules state a common measure without embedding the bracket.
	p.RulesPrimary = "This market will resolve according to the change in total nonfarm payroll employment reported by the BLS Employment Situation Summary for December 2026."
	a = DescribeRules(p)
	if a.Fields["comparator"].Value != "lt" || a.Fields["lower_threshold"].Value != "0" || a.Fields["reference_period"].Value != "2026-12" {
		t.Fatal(a)
	}
	k = payrollContract("kalshi", "k", "Will jobs be above zero?", "above 0")
	if CompareRuleSpecs(a, DescribeRules(k)).Conflicts == 0 {
		t.Fatal("loss treated as gain")
	}
	for _, predicate := range []string{"above -75,000", "above -75k", "greater than -75000"} {
		c := payrollContract("kalshi", "k", "Payroll threshold?", predicate)
		f := DescribeRules(c)
		if f.Fields["lower_threshold"].Value != "-75000" {
			t.Fatal(predicate, f)
		}
	}
}
func TestRuleSpecsUnknownsAndContradictionsCannotBecomeMatches(t *testing.T) {
	empty := CompareRuleSpecs(DescribeRules(Contract{}), DescribeRules(Contract{}))
	if empty.OrdinaryMissing == 0 || empty.Matches != 0 || empty.Status != "unresolved_ordinary_terms" || empty.PricingEligible {
		t.Fatal(empty)
	}
	if c := CompareRuleSpecs(RuleSpec{}, RuleSpec{}); c.OrdinaryMissing == 0 {
		t.Fatal(c)
	}
	c := payrollContract("polymarket", "p", "Will jobs be at least 125k?", "above 125000")
	if DescribeRules(c).Fields["comparator"].Status != "conflict" {
		t.Fatal("contradictory title silently replaced")
	}
	c = payrollContract("polymarket", "p", "Will unemployment exceed 125000%?", "above 125000")
	if DescribeRules(c).Fields["event"].Status != "conflict" {
		t.Fatal("unemployment title treated as payroll")
	}
	for _, value := range []string{"above 12,50", "above 125kfoo", "above 125.0.0", "not above 125000"} {
		k, _, _, _ := rulePredicate(value)
		if k != "" {
			t.Fatal("malformed predicate accepted", value)
		}
	}
}
func TestRuleSpecsDoNotInferPeriodsOrRulesFromTradingDeadline(t *testing.T) {
	c := payrollContract("polymarket", "p", "Will jobs be above 125000?", "above 125000")
	c.RulesPrimary = strings.ReplaceAll(c.RulesPrimary, "December 2026", "December")
	c.Deadline = "2027-01-08T13:30:00Z"
	f := DescribeRules(c)
	if f.Fields["reference_period"].Value != "" {
		t.Fatal(f)
	}
	c.RulesPrimary += "\n\nIf no data for December 2026 is available, use January 2027 data."
	if f = DescribeRules(c); f.Fields["reference_period"].Value != "" {
		t.Fatal("fallback became observation", f)
	}
}
func TestRuleMatchingIsIndependentOfWordingAndNeverApproves(t *testing.T) {
	p := payrollContract("polymarket", "p", "A monthly release outcome?", "above 125k")
	k := payrollContract("kalshi", "k", "Domestic labor statistics?", "greater than 125000")
	found, total, stats, err := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{ExactRules: true, Threshold: 1, Top: 5})
	if err != nil || total != 1 || len(found) != 1 || stats.RuleSurvivors != 1 {
		t.Fatal(found, total, stats, err)
	}
	c := found[0]
	if c.Rules.OrdinaryMissing != 0 || c.Rules.Unknown == 0 || c.Rules.PricingEligible || c.Status != "needs_review" || c.Similarity != 0 || c.Rules.Status != "ordinary_terms_match_needs_rule_review" {
		t.Fatal(c)
	}
	// Equal missing policy values remain unknown even when ordinary terms align.
	for _, check := range c.Rules.Checks {
		if check.Dimension == "cancellation" && check.Status != "unresolved" {
			t.Fatal(check)
		}
	}
}
func TestRuleMatchingUsesSettlementPoliciesWithoutInventingRevisionConflicts(t *testing.T) {
	p := payrollContract("polymarket", "p", "Monthly release?", "above 125000")
	k := payrollContract("kalshi", "k", "Monthly release?", "above 125000")
	p.RulesPrimary += "\n\nIf the event is canceled, this market will resolve to No."
	k.RulesPrimary += "\n\nIf the event is canceled, this market will resolve to Yes."
	_, total, stats, err := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{ExactRules: true, Threshold: .45, Top: 5})
	if err != nil || total != 0 || stats.RuleConflicts != 1 {
		t.Fatal(total, stats, err)
	}
	p.RulesPrimary = payrollContract("polymarket", "p", "Monthly release?", "above 125000").RulesPrimary + "\n\nAny revisions to the data after the first release will not count toward this market's resolution."
	k.RulesPrimary = payrollContract("kalshi", "k", "Monthly release?", "above 125000").RulesPrimary + "\n\nRevisions to the Underlying made after Expiration will not be accounted for in determining the Expiration Value."
	r := CompareRuleSpecs(DescribeRules(p), DescribeRules(k))
	for _, c := range r.Checks {
		if c.Dimension == "revisions" && c.Status != "unresolved" {
			t.Fatal(c)
		}
	}
}
func TestRuleMatchingRetainsBoundsTrackingAndCancellation(t *testing.T) {
	p := payrollContract("polymarket", "p", "Monthly release?", "above 125000")
	k := payrollContract("kalshi", "k", "Monthly release?", "above 125000")
	found, total, stats, err := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{ExactRules: true, Threshold: .45, Top: 1, TrackedPairs: map[string]bool{PairKey("p", "k"): true}})
	if err != nil || total != 0 || len(found) != 0 || stats.TrackedPairs != 1 {
		t.Fatal(found, total, stats, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := FindDetailed(ctx, []Contract{p}, []Contract{k}, Options{ExactRules: true, Threshold: .45, Top: 1}); err == nil {
		t.Fatal("cancellation ignored")
	}
	// A bounded diagnostic sample must not hide aggregate conflict counts.
	ks := []Contract{}
	for i := 0; i < 30; i++ {
		item := k
		item.ID = fmt.Sprint(i)
		item.RulesPrimary = strings.ReplaceAll(item.RulesPrimary, "above 125000", "at least 125000")
		ks = append(ks, item)
	}
	_, _, stats, err = FindDetailed(context.Background(), []Contract{p}, ks, Options{ExactRules: true, Threshold: .45, Top: 1})
	if err != nil || stats.RuleConflicts != 30 || len(stats.RuleExamples) != 20 {
		t.Fatal(stats, err)
	}
}

func TestRuleSpecsKeepTemporalAndCutoffParametersUnresolved(t *testing.T) {
	p := payrollContract("polymarket", "p", "Will jobs be above 125000 in November?", "above 125000")
	if DescribeRules(p).Fields["reference_period"].Value != "" {
		t.Fatal("conflicting month guessed")
	}
	p = payrollContract("polymarket", "p", "Monthly release?", "above 125000")
	k := payrollContract("kalshi", "k", "Monthly release?", "above 125000")
	a, b := DescribeRules(p), DescribeRules(k)
	a.Fields["observation_time"] = documented("08:30 ET", "source")
	b.Fields["observation_time"] = documented("13:30 UTC", "source")
	a.Fields["revisions"] = documented("exclude_after_expiration", "source")
	b.Fields["revisions"] = documented("exclude_after_expiration", "source")
	r := CompareRuleSpecs(a, b)
	for _, check := range r.Checks {
		if (check.Dimension == "observation_time" || check.Dimension == "revisions") && check.Status != "unresolved" {
			t.Fatal(check)
		}
	}
	if r.PricingEligible {
		t.Fatal("pricing enabled")
	}
}

func TestSharedMissingSeasonalityCannotSatisfyAnOrdinaryMatch(t *testing.T) {
	p := payrollContract("polymarket", "p", "Monthly release?", "above 125000")
	k := payrollContract("kalshi", "k", "Monthly release?", "above 125000")
	p.RulesPrimary = strings.ReplaceAll(p.RulesPrimary, ", seasonally adjusted,", "")
	k.RulesPrimary = strings.ReplaceAll(k.RulesPrimary, ", seasonally adjusted,", "")
	found, total, stats, err := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{ExactRules: true, Threshold: .45, Top: 1})
	if err != nil || total != 0 || len(found) != 0 || stats.RuleUnresolved != 1 {
		t.Fatal("shared missing fact became an ordinary match", err)
	}
}

func TestUnsupportedPrimaryComparisonsCannotBeRescuedByTitle(t *testing.T) {
	for _, predicate := range []string{"higher than 125000", "above 125000 and below 150000", "above 12,50", "between -25000 and 0"} {
		c := payrollContract("polymarket", "p", "Will jobs be at least 125000?", predicate)
		if field := DescribeRules(c).Fields["comparator"]; field.Status != "unresolved" {
			t.Fatal("unsupported primary rule got a title-only match", predicate, field)
		}
	}
}
