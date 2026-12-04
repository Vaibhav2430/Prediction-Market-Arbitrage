package matching

import (
	"regexp"
	"strings"
)

// RuleCheck is a narrow API-wording screen, never a legal equivalence finding.
type RuleCheck struct {
	Dimension          string   `json:"dimension"`
	Status             string   `json:"status"`
	PolymarketValue    string   `json:"polymarket_value,omitempty"`
	KalshiValue        string   `json:"kalshi_value,omitempty"`
	PolymarketEvidence []string `json:"polymarket_evidence"`
	KalshiEvidence     []string `json:"kalshi_evidence"`
	Reason             string   `json:"reason"`
}
type SettlementScreen struct {
	Status          string      `json:"status"`
	Scope           string      `json:"scope"`
	Matches         int         `json:"documented_matches"`
	Conflicts       int         `json:"known_conflicts"`
	Unknown         int         `json:"unresolved_dimensions"`
	PricingEligible bool        `json:"pricing_eligible"`
	Checks          []RuleCheck `json:"checks"`
}
type policy struct {
	value    string
	evidence []string
}

func apiRules(c Contract) string {
	return strings.Join(strings.Fields(c.RulesPrimary+"\n"+c.RulesSecondary), " ")
}

// These patterns deliberately require complete, narrow clauses. A bare mention
// of cancellation, revisions or a timestamp is insufficient. Titles, trading
// deadlines, and unrelated examples are never used as settlement policies.
var unsupportedPolicyContext = regexp.MustCompile(`(?i)\b(example|hypothetical|superseded|unless|except|not applicable|does not apply|not true|do not use)\b`)
var cancelRule = regexp.MustCompile(`(?i)(?:^|[.\n]\s*)if (?:the )?(?:event|game|match) is (?:cancelled|canceled), (?:this |the )?market will resolve (?:to )?(50-50|yes|no|a fair price)\.`)
var missingRules = []struct {
	pattern *regexp.Regexp
	value   string
}{
	{regexp.MustCompile(`(?i)if no data for the specified month is released by the date the next month's data is scheduled to be released, this market will resolve based on data from the last available month\.`), "next_month_scheduled_release:last_available_month"},
	{regexp.MustCompile(`(?i)if no statement is released by the end date of the next scheduled meeting, this market will resolve to the ["“]no change["”] bracket\.`), "next_scheduled_meeting_end:no_change"},
	{regexp.MustCompile(`(?i)if no data is available at the expiration date at the expiration time, then the market will resolve based on the last available month[’']s data\.`), "expiration:last_available_month"},
}
var revisionRules = []struct {
	pattern *regexp.Regexp
	value   string
}{
	{regexp.MustCompile(`(?i)any revisions to the data after the first release will not count toward this market's resolution\.`), "exclude_after_first_release"},
	{regexp.MustCompile(`(?i)revisions to the underlying made after expiration will not be accounted for in determining the expiration value\.`), "exclude_after_expiration"},
	{regexp.MustCompile(`(?i)revisions (?:to the data )?before expiration will be included\.`), "include_before_expiration"},
}

func recognized(c Contract, dimension string) policy {
	text := apiRules(c)
	if unsupportedPolicyContext.MatchString(text) {
		return policy{}
	}
	values := map[string]bool{}
	evidence := []string{}
	add := func(value, excerpt string) {
		values[value] = true
		evidence = append(evidence, strings.TrimSpace(excerpt))
	}
	if dimension == "cancellation" {
		for _, m := range cancelRule.FindAllStringSubmatch(text, -1) {
			value := strings.ToLower(m[1])
			if value == "a fair price" {
				value = "exchange_fair_price"
			}
			add(value, m[0])
		}
	} else {
		rules := missingRules
		if dimension == "revisions" {
			rules = revisionRules
		}
		for _, rule := range rules {
			for _, m := range rule.pattern.FindAllString(text, -1) {
				add(rule.value, m)
			}
		}
	}
	// Multiple recognized policies can refer to different scopes or be conflicting.
	// Never select a convenient one or infer which takes precedence.
	if len(values) != 1 {
		return policy{evidence: evidence}
	}
	for value := range values {
		return policy{value, evidence}
	}
	return policy{evidence: evidence}
}
func ScreenSettlement(p, k Contract) SettlementScreen {
	r := SettlementScreen{Status: "needs_manual_settlement_review", Scope: "Recognized API clauses only. Linked PDF terms, Additional Details, clarification completeness and full scenario review are unverified. No prices or automatic approval.", Checks: []RuleCheck{}}
	for _, dimension := range []string{"cancellation", "missing_data_deadline", "revisions"} {
		a, b := recognized(p, dimension), recognized(k, dimension)
		check := RuleCheck{Dimension: dimension, Status: "unresolved", PolymarketValue: a.value, KalshiValue: b.value, PolymarketEvidence: a.evidence, KalshiEvidence: b.evidence, Reason: "One or both complete policies are missing, ambiguous or unsupported. Missing information is not agreement."}
		if a.value != "" && b.value != "" {
			if a.value == b.value {
				check.Status = "documented_match"
				check.Reason = "Same narrow policy recognized in API wording; applicability and full rules still require review."
			} else if dimension == "missing_data_deadline" && strings.Contains(a.value, "no_change") != strings.Contains(b.value, "no_change") {
				check.Reason = "Different missing-result triggers were recognized (meeting statement versus monthly data); a shared scenario has not been established."
			} else if dimension == "revisions" {
				// Excluding revisions after expiration does not prove that earlier revisions
				// are included. Keep that asymmetry unresolved rather than claiming a payout.
				if (a.value == "exclude_after_first_release" && b.value == "include_before_expiration") || (b.value == "exclude_after_first_release" && a.value == "include_before_expiration") {
					check.Status = "known_conflict"
					check.Reason = "Explicit first-release exclusion differs from explicit inclusion before expiration."
				} else {
					check.Reason = "Recognized revision cutoffs differ, but treatment of earlier corrections is not fully specified; no payout conflict is inferred."
				}
			} else {
				check.Status = "known_conflict"
				check.Reason = "Documented default policies differ for the recognized trigger. Withhold this candidate for settlement review; no actual payout or profit is asserted."
			}
		}
		switch check.Status {
		case "documented_match":
			r.Matches++
		case "known_conflict":
			r.Conflicts++
		default:
			r.Unknown++
		}
		r.Checks = append(r.Checks, check)
	}
	// Even three narrow matches cannot complete settlement review or allow prices.
	r.Checks = append(r.Checks, RuleCheck{Dimension: "full_settlement_review", Status: "unresolved", Reason: "Full source documents, exception scopes, outcome mapping and scenario review have not been verified by this API screen."})
	r.Unknown++
	if r.Conflicts > 0 {
		r.Status = "blocked_known_conflict"
	}
	return r
}
