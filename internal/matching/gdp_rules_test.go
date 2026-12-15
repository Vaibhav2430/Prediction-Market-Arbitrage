package matching

import (
	"context"
	"strings"
	"testing"
)

func gdpContract(venue, id, title, criterion string) Contract {
	return Contract{Venue: venue, ID: id, Title: title, RulesPrimary: "If US real GDP (as measured by the BEA's seasonally adjusted and annualized Advance Estimate) increases by " + criterion + ", then Yes.", RulesSecondary: "The market will expire at the first 10:00 AM following the release of the data for Q4 2026, or 3 months following that expected date of data release. Please note the Expiration Value is the one-decimal value published by the BEA."}
}
func TestGDPQuarterAndMoreThanParsing(t *testing.T) {
	c := gdpContract("kalshi", "k", "Will **real GDP** increase by more than 4.0% in Q4 2026?", "more than 4.0")
	s := DescribeRules(c)
	for key, want := range map[string]string{"event": "gdp_growth", "reference_period": "2026-Q4", "comparator": "gt", "lower_threshold": "4", "unit": "percent", "gdp_price_basis": "real", "gdp_annualization": "annualized", "seasonal_adjustment": "adjusted", "estimate_release": "advance"} {
		if s.Fields[key].Value != want {
			t.Fatalf("%s=%+v want %s", key, s.Fields[key], want)
		}
	}
	c.Title = "Will US GDP in the second quarter of 2026 be above 4%?"
	c.RulesSecondary = ""
	if f := DescribeRules(c); f.Fields["reference_period"].Value != "2026-Q2" || f.Fields["estimate_release"].Value != "advance" {
		t.Fatal("quarter and estimate confused", f.Fields["reference_period"], f.Fields["estimate_release"])
	}
	c.RulesSecondary = "Target data for Q3 2026."
	if f := DescribeRules(c); f.Fields["reference_period"].Status != "conflict" {
		t.Fatal("conflicting period silently selected")
	}
}
func TestGDPAnnualTargetIsNotPublicationQuarter(t *testing.T) {
	c := Contract{Venue: "polymarket", ID: "p", Title: "Will US GDP growth in 2026 be greater than 2.5%?", RulesPrimary: "This market will resolve according to the seasonally adjusted real GDP growth rate for the United States in 2026, as reported in the BEA Advance Estimate release for Q4 of 2026.\n\nThe relevant data will be the full-year real GDP growth rate, expressed as the percentage change from the annual level in 2025 to the annual level in 2026."}
	p := DescribeRules(c)
	if p.Fields["reference_period"].Value != "2026" || p.Fields["gdp_period_basis"].Value != "annual" || p.Fields["gdp_annualization"].Value != "annual_level_change" {
		t.Fatal("annual value confused with publication quarter")
	}
	k := DescribeRules(gdpContract("kalshi", "k", "US real GDP in Q4 2026 above 2.5%?", "more than 2.5"))
	result := CompareRuleSpecs(p, k)
	if result.Conflicts == 0 {
		t.Fatal("annual and quarterly measures matched")
	}
}
func TestGDPRealNominalAndAdjustmentAreDistinct(t *testing.T) {
	a := gdpContract("polymarket", "p", "US real GDP in Q4 2026 above 2%?", "more than 2")
	b := gdpContract("kalshi", "k", "US nominal GDP in Q4 2026 above 2%?", "more than 2")
	b.RulesPrimary = strings.ReplaceAll(b.RulesPrimary, "real GDP", "nominal GDP")
	if r := CompareRuleSpecs(DescribeRules(a), DescribeRules(b)); r.Conflicts == 0 {
		t.Fatal("real and nominal matched")
	}
	b = a
	b.Venue = "kalshi"
	b.ID = "k"
	b.RulesPrimary = strings.ReplaceAll(b.RulesPrimary, "seasonally adjusted", "not seasonally adjusted")
	s := DescribeRules(b)
	if s.Fields["seasonal_adjustment"].Value != "unadjusted" || s.Fields["comparator"].Value != "gt" {
		t.Fatal("adjustment negation swallowed outcome")
	}
	if r := CompareRuleSpecs(DescribeRules(a), s); r.Conflicts == 0 {
		t.Fatal("adjustment mismatch hidden")
	}
	b = a
	b.RulesPrimary = strings.ReplaceAll(b.RulesPrimary, "real GDP", "real or nominal GDP")
	if DescribeRules(b).Fields["gdp_price_basis"].Value != "" {
		t.Fatal("ambiguous basis selected")
	}
}
func TestGDPEstimateFallbackDoesNotSupplyOrdinaryPriceBasis(t *testing.T) {
	c := Contract{Venue: "polymarket", ID: "p", Title: "Will US GDP growth in Q4 2026 be above 4%?", RulesPrimary: "This market resolves according to the seasonally adjusted and annualized GDP Advance Estimate release for Q4 of 2026.\n\nIf the advance estimate is not released, this market will resolve based on the first officially published figure for real GDP for the specified quarter."}
	s := DescribeRules(c)
	if s.Fields["gdp_price_basis"].Value != "" || s.Fields["missing_advance_policy"].Value != "first_official_estimate_for_target_quarter" {
		t.Fatal("fallback changed ordinary measure")
	}
	c = gdpContract("polymarket", "p", "US real GDP in Q4 2026 above 4%?", "more than 4")
	c.RulesPrimary = strings.ReplaceAll(c.RulesPrimary, "Advance Estimate", "Second Estimate")
	if r := CompareRuleSpecs(DescribeRules(c), DescribeRules(gdpContract("kalshi", "k", c.Title, "more than 4"))); r.Conflicts == 0 {
		t.Fatal("advance and second estimates matched")
	}
	c.RulesPrimary = strings.ReplaceAll(c.RulesPrimary, "Second Estimate", "Advance or Second Estimate")
	if DescribeRules(c).Fields["estimate_release"].Value != "" {
		t.Fatal("alternative release chosen")
	}
}
func TestGDPBracketContradictionsAreNeverSilentlyReconciled(t *testing.T) {
	c := gdpContract("polymarket", "p", "Will US GDP in Q4 2026 be greater than 4.0%?", "greater than 4.0")
	c.OutcomeLabel = "≥4.0%"
	c.RulesPrimary += "\n\nIf the reported value falls exactly between two brackets, then this market will resolve to the higher range bracket."
	s := DescribeRules(c)
	if s.Fields["comparator"].Status != "conflict" || s.Fields["boundary_reconciliation"].Status != "unresolved" {
		t.Fatal("label replaced title")
	}
	if r := CompareRuleSpecs(s, DescribeRules(gdpContract("kalshi", "k", c.Title, "more than 4.0"))); r.Conflicts == 0 || r.PricingEligible {
		t.Fatal("inconsistent bracket matched")
	}
}
func TestGDPRangesAndMalformedCompounds(t *testing.T) {
	for _, text := range []string{"between 1.5% and 2.0%", "between -2% and -1%"} {
		p := parseGDPOutcome(text, false)
		if p.kind != "range" || p.inclusion != "" {
			t.Fatal(text, p)
		}
	}
	p := parseGDPOutcome("at least 1.5% and less than 2.0%", false)
	if p.lo != "1.5" || p.hi != "2" || p.inclusion != "lower_inclusive_upper_exclusive" {
		t.Fatal(p)
	}
	for _, text := range []string{"between 1% and 2,50%", "between 1% and 2% or above 3%", "at least 1% and less than 2% or above 3%", "between 2% and 1%"} {
		if p := parseGDPOutcome(text, false); p.kind != "" {
			t.Fatal("unsupported range parsed", text, p)
		}
	}
	c := gdpContract("polymarket", "p", "Will US real GDP in Q4 2026 be between 1.5% and 2.0%?", "between 1.5 and 2.0")
	if f := DescribeRules(c); f.Fields["range_endpoint_inclusion"].Status != "unresolved" {
		t.Fatal("display interval supplied inclusion")
	}
}
func TestGDPMatchingSupportedFactsStillRequiresFullReview(t *testing.T) {
	p := gdpContract("polymarket", "p", "A national release outcome?", "more than 4.0")
	k := gdpContract("kalshi", "k", "A domestic growth observation?", "greater than 4")
	// Unit is explicit in the normative text when unrelated titles contain none.
	p.RulesPrimary = strings.ReplaceAll(p.RulesPrimary, "4.0", "4.0 percent")
	k.RulesPrimary = strings.ReplaceAll(k.RulesPrimary, "than 4", "than 4 percent")
	matches, total, _, e := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{ExactRules: true, Threshold: 1, Top: 5})
	if e != nil || total != 1 || len(matches) != 1 {
		t.Fatal("documented GDP terms were not matched", total, e)
	}
	if matches[0].Rules.PricingEligible || matches[0].Status != "needs_review" {
		t.Fatal("GDP match auto-approved")
	}
}

func TestGDPDecreaseHasNegativeBoundary(t *testing.T) {
	c := gdpContract("kalshi", "k", "Will US real GDP decrease by more than 2.5% in Q4 2026?", "more than 2.5")
	c.RulesPrimary = strings.ReplaceAll(c.RulesPrimary, "increases by", "decreases by")
	s := DescribeRules(c)
	if s.Fields["comparator"].Value != "lt" || s.Fields["lower_threshold"].Value != "-2.5" {
		t.Fatal("decrease direction lost", s.Fields["comparator"], s.Fields["lower_threshold"])
	}
	for _, text := range []string{"decreases by more than -2%", "decreases by less than 2%"} {
		if p := parseGDPOutcome(text, false); p.kind != "" {
			t.Fatal("ambiguous decrease forced into a simple threshold", p)
		}
	}
	c = Contract{Title: "Will US debt be above 100% of GDP?", RulesPrimary: "US debt as a percent of GDP is above 100."}
	if DescribeRules(c).Fields["event"].Value == "gdp_growth" {
		t.Fatal("GDP mentioned as denominator became GDP growth")
	}
}

func TestGDPBracketBoundaryConflictRetainsOnlyCommonFacts(t *testing.T) {
	p := gdpContract("polymarket", "p", "Will US GDP in Q4 2026 be greater than 4.0%?", "greater than 4.0")
	p.OutcomeLabel = "≥4.0%"
	p.RulesPrimary += "\n\nIf the reported value falls exactly between two brackets, then this market will resolve to the higher range bracket."
	spec := DescribeRules(p)
	if spec.Fields["lower_threshold"].Value != "4" || spec.Fields["lower_threshold"].Status != "documented" || spec.Fields["outcome_kind"].Value != "threshold" || spec.Fields["comparator"].Status != "conflict" || spec.Fields["boundary_reconciliation"].Status != "unresolved" {
		t.Fatal("common boundary erased or inclusion silently chosen", spec.Fields)
	}
	for _, threshold := range []string{"0.0", "0.5", "1.0", "1.5", "2.0", "2.5", "3.0", "3.5"} {
		t.Run(threshold, func(t *testing.T) {
			k := gdpContract("kalshi", "k", "US real GDP in Q4 2026 above "+threshold+"%?", "more than "+threshold)
			r := CompareRuleSpecs(spec, DescribeRules(k))
			found := false
			for _, check := range r.Checks {
				if check.Dimension == "lower_threshold" && check.Status == "known_conflict" && check.Reason == "Documented field values differ" {
					found = true
				}
			}
			if !found || r.PricingEligible {
				t.Fatal("different thresholds hidden by equality ambiguity", r)
			}
			matches, total, _, err := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{ExactRules: true, Threshold: 1, Top: 5})
			if err != nil || total != 0 || len(matches) != 0 {
				t.Fatal("different-threshold pair reached review queue", err, total)
			}
		})
	}
	k := gdpContract("kalshi", "k", "US real GDP in Q4 2026 above 4.0%?", "more than 4.0")
	r := CompareRuleSpecs(spec, DescribeRules(k))
	if r.Conflicts == 0 || r.PricingEligible {
		t.Fatal("equal threshold cleared the inclusion conflict")
	}
	for _, label := range []string{"≥5%", "≤4%", "3.5% to 4.0%"} {
		p.OutcomeLabel = label
		if f := DescribeRules(p).Fields["lower_threshold"]; f.Status != "conflict" {
			t.Fatal("distinct predicate collapsed into a common boundary", label, f)
		}
	}
}

func TestGDPLessThanBoundaryAlsoPreservesEqualityAmbiguity(t *testing.T) {
	c := gdpContract("polymarket", "p", "US GDP in Q4 2026 below -1%?", "less than -1")
	c.OutcomeLabel = "≤-1%"
	s := DescribeRules(c)
	if s.Fields["lower_threshold"].Value != "-1" || s.Fields["lower_threshold"].Status != "documented" || s.Fields["comparator"].Status != "conflict" {
		t.Fatal("strict/inclusive lower-tail boundary was altered", s.Fields)
	}
}
