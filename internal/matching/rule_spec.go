package matching

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// RuleField is a narrow, evidence-backed extraction. An empty value is unknown;
// equal empty fields must never become a match. This is not semantic proof.
type RuleField struct {
	Value    string   `json:"value,omitempty"`
	Status   string   `json:"status"`
	Evidence []string `json:"evidence"`
}
type RuleSpec struct {
	Venue            string               `json:"venue"`
	ID               string               `json:"id"`
	Scope            string               `json:"scope"`
	Fields           map[string]RuleField `json:"fields"`
	RequiredOrdinary []string             `json:"required_ordinary_fields"`
}
type RuleComparison struct {
	Polymarket      RuleSpec    `json:"polymarket"`
	Kalshi          RuleSpec    `json:"kalshi"`
	Status          string      `json:"status"`
	Matches         int         `json:"documented_matches"`
	Conflicts       int         `json:"known_conflicts"`
	Unknown         int         `json:"unresolved_fields"`
	OrdinaryMissing int         `json:"unresolved_ordinary_fields"`
	Checks          []RuleCheck `json:"checks"`
	PricingEligible bool        `json:"pricing_eligible"`
}

var signedRuleAmount = `(-?[0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?\s*[kKmM]?)`
var signedRuleThreshold = regexp.MustCompile(`(?i)\b(at least|at most|greater than or equal to|less than or equal to|greater than|less than|above|below|over|under|exceeds?)\s*\$?\s*` + signedRuleAmount)
var signedRuleSymbol = regexp.MustCompile(`(>=|<=|[<>≥≤])\s*\$?\s*` + signedRuleAmount)
var payrollMeasure = regexp.MustCompile(`(?i)\btotal non[- ]?farm payroll employment\b`)
var blsName = regexp.MustCompile(`(?i)\b(?:BLS|Bureau of Labor Statistics)\b`)
var employmentReport = regexp.MustCompile(`(?i)\bemployment situation (?:summary|report)\b`)
var payrollLoss = regexp.MustCompile(`(?i)^will the us lose jobs in (january|february|march|april|may|june|july|august|september|october|november|december)(?: (20[0-9]{2}))?\?$`)

func signedAmount(s string) (string, bool) {
	s = strings.TrimSpace(s)
	negative := strings.HasPrefix(s, "-")
	value, ok := normalizedAmount(strings.TrimPrefix(s, "-"))
	if !ok {
		return "", false
	}
	if negative && value != "0" {
		value = "-" + value
	}
	return value, true
}
func rulePredicate(text string) (kind, op, lower, upper string) {
	if negationPattern.MatchString(text) || unsupportedPolicyContext.MatchString(text) {
		return
	}
	matches := signedRuleThreshold.FindAllStringSubmatch(text, -1)
	symbols := signedRuleSymbol.FindAllStringSubmatch(text, -1)
	if len(matches)+len(symbols) > 1 {
		return
	}
	if len(matches) == 1 {
		index := signedRuleThreshold.FindStringIndex(text)
		if !completeNumber(text, index[1]) {
			return
		}
		value, ok := signedAmount(matches[0][2])
		if !ok {
			return
		}
		ops := map[string]string{"at least": "gte", "at most": "lte", "greater than or equal to": "gte", "less than or equal to": "lte", "greater than": "gt", "less than": "lt", "above": "gt", "below": "lt", "over": "gt", "under": "lt", "exceeds": "gt", "exceed": "gt"}
		return "threshold", ops[strings.ToLower(matches[0][1])], value, ""
	}
	if len(symbols) == 1 {
		index := signedRuleSymbol.FindStringIndex(text)
		if !completeNumber(text, index[1]) {
			return
		}
		value, ok := signedAmount(symbols[0][2])
		if !ok {
			return
		}
		ops := map[string]string{">=": "gte", "<=": "lte", ">": "gt", "<": "lt", "≥": "gte", "≤": "lte"}
		return "threshold", ops[symbols[0][1]], value, ""
	}
	// Negative ranges and unsupported endpoint semantics stay unknown. In
	// particular, never drop a minus sign through the older unsigned patterns.
	if strings.Contains(text, "-") {
		return
	}
	returnPredicate := func() (string, string, string, string) { k, d, l, u, _ := predicate(text); return k, d, l, u }
	return returnPredicate()
}
func completeNumber(text string, end int) bool {
	for end > 0 && (text[end-1] == ' ' || text[end-1] == '\t' || text[end-1] == '\n' || text[end-1] == '\r') {
		end--
	}
	if end >= len(text) {
		return true
	}
	ch := text[end]
	if ch == ',' {
		rest := strings.TrimLeft(text[end+1:], " \t\n\r")
		// A sentence comma before words differs from a malformed thousands
		// group. Never accept a comma followed by another numeric fragment.
		return len(rest) > 0 && ((rest[0] >= 'a' && rest[0] <= 'z') || (rest[0] >= 'A' && rest[0] <= 'Z'))
	}
	if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
		return false
	}
	if ch == '.' && end+1 < len(text) && text[end+1] >= '0' && text[end+1] <= '9' {
		return false
	}
	return true
}
func payrollPeriod(c Contract, first string) string {
	values := map[string]bool{}
	for _, match := range monthlyPeriodPattern.FindAllStringSubmatch(c.Title+" "+first, -1) {
		month := monthNumber(match[1])
		if month == 0 {
			for i, m := range []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"} {
				if strings.EqualFold(match[1], m) {
					month = i + 1
				}
			}
		}
		if month > 0 {
			values[fmt.Sprintf("%s-%02d", match[2], month)] = true
		}
	}
	if len(values) != 1 {
		return ""
	}
	for value := range values {
		names := regexp.MustCompile(`(?i)\b(january|february|march|april|may|june|july|august|september|october|november|december)\b`).FindAllString(c.Title, -1)
		for _, name := range names {
			if !strings.HasSuffix(value, fmt.Sprintf("-%02d", monthNumber(name))) {
				return ""
			}
		}
		return value
	}
	return ""
}

func excerpt(value string) string {
	r := []rune(value)
	if len(r) > 512 {
		return string(r[:512]) + " [excerpt truncated]"
	}
	return value
}
func documented(value string, evidence ...string) RuleField {
	r := RuleField{Value: value, Status: "unresolved", Evidence: []string{}}
	for _, e := range evidence {
		if strings.TrimSpace(e) != "" {
			r.Evidence = append(r.Evidence, excerpt(e))
		}
	}
	if value != "" && len(r.Evidence) > 0 {
		r.Status = "documented"
	} else {
		r.Value = ""
	}
	return r
}

func DescribeRules(c Contract) RuleSpec {
	// Do not mistake a fallback date, example or trading deadline for the
	// underlying event's period or observation. Full text is still preserved in
	// the candidate Contract for manual inspection.
	first := strings.Split(c.RulesPrimary, "\n\n")[0]
	base := c
	base.RulesPrimary = first
	base.RulesSecondary = ""
	facts := Extract(base)
	s := RuleSpec{Venue: c.Venue, ID: c.ID, Scope: "Narrow API wording and explicit titles only; linked terms and clarifications are not automatically interpreted. Evidence excerpts capped at 512 characters.", Fields: map[string]RuleField{},
		RequiredOrdinary: []string{"event", "reference_period", "measurement", "unit", "outcome_kind", "comparator", "lower_threshold", "resolution_source", "observation_event"}}
	set := func(key, value string, evidence ...string) { s.Fields[key] = documented(value, evidence...) }
	set("event", facts.Subject, c.Title)
	set("reference_period", facts.ObservationPeriod, facts.Evidence["observation_period"])
	set("measurement", facts.Measurement, facts.Evidence["measurement"])
	set("resolution_source", facts.Source, facts.Evidence["resolution_source"])
	set("observation_event", facts.Mode, first)
	set("unit", "")
	if strings.Contains(c.Title, "%") {
		set("unit", "percent", c.Title)
	}
	if strings.Contains(c.Title, "°F") {
		set("unit", "fahrenheit", c.Title)
	}
	if strings.Contains(c.Title, "°C") {
		set("unit", "celsius", c.Title)
	}
	if regexp.MustCompile(`(?i)\b(?:USD|US dollars)\b`).MatchString(c.Title + " " + first) {
		set("unit", "usd", c.Title, first)
	}
	if facts.Subject != "" && facts.Fed == nil && facts.Station == "" {
		// A shared asset name does not establish the same spot/index/pair.
		s.RequiredOrdinary = append(s.RequiredOrdinary, "instrument")
		set("instrument", "")
	}
	if facts.Station != "" {
		set("event", "temperature_at_"+facts.Station, facts.Evidence["observation_station"])
		if facts.Observation.Year > 0 && facts.Observation.Month > 0 && facts.Observation.Day > 0 {
			set("reference_period", fmt.Sprintf("%04d-%02d-%02d", facts.Observation.Year, facts.Observation.Month, facts.Observation.Day), facts.Evidence["observation_date"])
		}
	}
	if facts.Fed != nil {
		set("event", "fomc_rate_decision", c.Title)
		set("reference_period", facts.Fed.Meeting, first, c.Title)
		set("measurement", facts.Fed.Instrument, first)
		// Action and rounding are essential; their absence cannot become equality.
		s.RequiredOrdinary = append(s.RequiredOrdinary, "fed_action", "fed_amount", "fed_boundary", "fed_rounding")
		set("fed_action", facts.Fed.Action, c.Title)
		set("fed_amount", facts.Fed.Amount, c.Title)
		set("fed_boundary", facts.Fed.Boundary, c.Title)
		set("fed_rounding", facts.Fed.Rounding, c.RulesPrimary)
	}
	isPayroll := payrollMeasure.MatchString(first) && blsName.MatchString(first) && employmentReport.MatchString(first)
	if isPayroll {
		set("event", "us_nonfarm_payroll_change", first)
		set("reference_period", payrollPeriod(c, first), c.Title, first)
		set("measurement", "reported_total_nonfarm_payroll_employment_change", first)
		set("unit", "jobs", first)
		set("resolution_source", "bls_employment_situation", first)
		set("observation_event", "target_month_employment_report", first)
		s.RequiredOrdinary = append(s.RequiredOrdinary, "seasonal_adjustment")
		if facts.Subject != "" || strings.Contains(strings.ToLower(c.Title), "unemployment") {
			s.Fields["event"] = RuleField{Status: "conflict", Evidence: []string{excerpt(c.Title), excerpt(first)}}
		}
		if strings.Contains(c.Title, "%") || strings.Contains(c.Title, "$") {
			s.Fields["unit"] = RuleField{Status: "conflict", Evidence: []string{excerpt(c.Title), excerpt(first)}}
		}
		text := strings.ToLower(first)
		set("seasonal_adjustment", "")
		if strings.Contains(text, "not seasonally adjusted") {
			set("seasonal_adjustment", "unadjusted", first)
		} else if strings.Contains(text, "seasonally adjusted") {
			set("seasonal_adjustment", "adjusted", first)
		}
	} else if strings.Contains(strings.ToLower(first), "unemployment rate") {
		set("event", "unemployment_rate", first)
	}
	// Collect all independently stated predicates. A contradictory title or rule
	// is a self-conflict, never resolved by selecting a convenient source.
	predicates := map[string][]string{}
	for _, text := range []string{first, c.Title, c.YesLabel} {
		kind, op, lo, hi := rulePredicate(text)
		if kind != "" {
			key := strings.Join([]string{kind, op, lo, hi}, "|")
			predicates[key] = append(predicates[key], text)
		}
	}
	if isPayroll && payrollLoss.MatchString(c.Title) {
		// Only the explicit monthly US-payroll loss question is supported. Validate
		// its month/year against the primary target period, not the release date.
		m := payrollLoss.FindStringSubmatch(c.Title)
		if strings.HasSuffix(s.Fields["reference_period"].Value, "-"+fmt.Sprintf("%02d", monthNumber(m[1]))) && (m[2] == "" || strings.HasPrefix(s.Fields["reference_period"].Value, m[2]+"-")) {
			predicates["threshold|lt|0|"] = append(predicates["threshold|lt|0|"], c.Title)
		}
	}
	for _, key := range []string{"outcome_kind", "comparator", "lower_threshold", "upper_threshold"} {
		set(key, "")
	}
	if len(predicates) == 1 {
		for value, evidence := range predicates {
			parts := strings.Split(value, "|")
			for i, key := range []string{"outcome_kind", "comparator", "lower_threshold", "upper_threshold"} {
				set(key, parts[i], evidence...)
			}
			if parts[0] == "range" {
				s.RequiredOrdinary = append(s.RequiredOrdinary, "upper_threshold", "range_endpoint_inclusion")
				set("range_endpoint_inclusion", "") // A display range alone never supplies inclusion.
			}
		}
	} else if len(predicates) > 1 {
		for _, key := range []string{"outcome_kind", "comparator", "lower_threshold"} {
			s.Fields[key] = RuleField{Status: "conflict", Evidence: []string{"Primary rule/title/YES label predicates disagree"}}
		}
	}
	// Unsupported negation/exception context in primary rules cannot be rescued
	// by a simpler display title.
	primaryKind, _, _, _ := rulePredicate(first)
	primaryHasComparison := signedRuleThreshold.MatchString(first) || signedRuleSymbol.MatchString(first) || regexp.MustCompile(`(?i)\b(?:higher than|lower than|more than|fewer than|between|from)\s*[-$0-9]`).MatchString(first)
	if negationPattern.MatchString(first) || unsupportedPolicyContext.MatchString(first) || (primaryKind == "" && primaryHasComparison) {
		for _, key := range []string{"outcome_kind", "comparator", "lower_threshold"} {
			set(key, "")
		}
	}
	set("settlement_cutoff", "") // Trading close/expiration metadata is not a proven settlement rule.
	set("observation_time", "")
	if facts.Observation.Clock != "" && facts.Observation.Zone != "" {
		set("observation_time", facts.Observation.Clock+" "+facts.Observation.Zone, facts.Evidence["observation_clock"])
	}
	if facts.Mode == "point" {
		s.RequiredOrdinary = append(s.RequiredOrdinary, "observation_time")
	}
	for _, key := range []string{"cancellation", "missing_data_deadline", "revisions"} {
		p := recognized(c, key)
		set(key, p.value, p.evidence...)
	}
	describeGDP(c, &s)
	return s
}
func monthNumber(name string) int {
	months := []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"}
	for i, m := range months {
		if strings.EqualFold(m, name) {
			return i + 1
		}
	}
	return 0
}

func CompareRuleSpecs(a, b RuleSpec) RuleComparison {
	r := RuleComparison{Polymarket: a, Kalshi: b, Checks: []RuleCheck{}}
	required := map[string]bool{}
	for _, key := range []string{"event", "reference_period", "measurement", "unit", "outcome_kind", "comparator", "lower_threshold", "resolution_source", "observation_event"} {
		required[key] = true
	}
	for _, key := range append(append([]string{}, a.RequiredOrdinary...), b.RequiredOrdinary...) {
		required[key] = true
	}
	keys := map[string]bool{}
	for key := range required {
		keys[key] = true
	}
	for key := range a.Fields {
		keys[key] = true
	}
	for key := range b.Fields {
		keys[key] = true
	}
	// Upper bounds are applicable only to ranges, rather than treating absent
	// upper thresholds on two one-sided predicates as a spurious missing fact.
	if a.Fields["outcome_kind"].Value != "range" && b.Fields["outcome_kind"].Value != "range" {
		delete(keys, "upper_threshold")
	}
	names := []string{}
	for key := range keys {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		x, y := a.Fields[key], b.Fields[key]
		check := RuleCheck{Dimension: key, Status: "unresolved", PolymarketValue: x.Value, KalshiValue: y.Value, PolymarketEvidence: x.Evidence, KalshiEvidence: y.Evidence, Reason: "Missing or unsupported evidence is not agreement"}
		if x.Status == "conflict" || y.Status == "conflict" {
			check.Status = "known_conflict"
			check.Reason = "Contradictory predicates within at least one contract"
		} else if x.Status == "documented" && y.Status == "documented" && x.Value != "" && y.Value != "" {
			if x.Value == y.Value {
				check.Status = "documented_match"
				check.Reason = "Same explicitly extracted field; full applicability still requires manual review"
			} else {
				check.Status = "known_conflict"
				check.Reason = "Documented field values differ"
			}
		}
		if key == "observation_time" && check.Status == "known_conflict" && x.Status == "documented" && y.Status == "documented" {
			xa, ya := strings.Fields(x.Value), strings.Fields(y.Value)
			if len(xa) == 2 && len(ya) == 2 && xa[1] != ya[1] {
				check.Status = "unresolved"
				check.Reason = "Different time-zone expressions need a verified observation date and instant before comparison"
			}
		}
		// Equal agency names or distinct policy triggers do not resolve how
		// revisions and missing-result cases overlap.
		if (key == "missing_data_deadline" || key == "revisions") && check.Status == "documented_match" && strings.Contains(x.Value, "expiration") && (a.Fields["settlement_cutoff"].Status != "documented" || b.Fields["settlement_cutoff"].Status != "documented") {
			check.Status = "unresolved"
			check.Reason = "Matching expiration-based wording does not establish the same cutoff instant"
		}
		if check.Status == "known_conflict" && x.Status == "documented" && y.Status == "documented" {
			if key == "revisions" && !((x.Value == "exclude_after_first_release" && y.Value == "include_before_expiration") || (y.Value == "exclude_after_first_release" && x.Value == "include_before_expiration")) {
				check.Status = "unresolved"
				check.Reason = "Different revision cutoffs do not establish treatment before each cutoff"
			}
			if key == "missing_data_deadline" && strings.Contains(x.Value, "no_change") != strings.Contains(y.Value, "no_change") {
				check.Status = "unresolved"
				check.Reason = "Different missing-result triggers require a shared scenario before comparing payouts"
			}
		}
		switch check.Status {
		case "documented_match":
			r.Matches++
		case "known_conflict":
			r.Conflicts++
		default:
			r.Unknown++
			if required[key] {
				r.OrdinaryMissing++
			}
		}
		r.Checks = append(r.Checks, check)
	}
	r.Unknown++
	r.Checks = append(r.Checks, RuleCheck{Dimension: "full_settlement_review", Status: "unresolved", Reason: "Linked terms, clarifications, outcome direction and exceptional payout scenarios require manual review"})
	r.Status = "documented_fields_match_needs_manual_review"
	if r.Unknown > 1 {
		r.Status = "ordinary_terms_match_needs_rule_review"
	}
	if r.OrdinaryMissing > 0 {
		r.Status = "unresolved_ordinary_terms"
	}
	if r.Conflicts > 0 {
		r.Status = "known_conflict"
	}
	return r
}
