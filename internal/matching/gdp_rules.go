package matching

import (
	"math/big"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var gdpGrowthContext = regexp.MustCompile(`(?i)(?:\bGDP\s+growth\b|\b(?:GDP|gross domestic product)\b[^\n.!?]{0,250}\b(?:increases?|decreases?|growth|percent(?:age)? change)\b)`)
var gdpDecline = regexp.MustCompile(`(?i)\bdecreases? by (greater than or equal to|greater than|at least)\s*` + signedRuleAmount)
var gdpName = regexp.MustCompile(`(?i)\b(?:GDP|gross domestic product)\b`)
var gdpQuarter = regexp.MustCompile(`(?i)\bQ([1-4])\s+(?:of\s+)?(20[0-9]{2})\b`)
var gdpNamedQuarter = regexp.MustCompile(`(?i)\b(first|second|third|fourth) quarter (?:of )?(20[0-9]{2})\b`)
var gdpAnnualTitle = regexp.MustCompile(`(?i)\bGDP growth in (20[0-9]{2})\b`)
var gdpAnnualTarget = regexp.MustCompile(`(?i)\breal GDP growth rate for the United States in (20[0-9]{2})\b`)
var gdpRange = regexp.MustCompile(`(?i)\b(?:between|from)\s*` + signedRuleAmount + `\s*%?\s*(?:and|to|–)\s*` + signedRuleAmount + `\s*%?`)
var gdpLabelRange = regexp.MustCompile(`(?i)^\s*` + signedRuleAmount + `\s*%?\s*(?:to|–|-)\s*` + signedRuleAmount + `\s*%?\s*$`)
var gdpExplicitRange = regexp.MustCompile(`(?i)\b(at least|greater than or equal to|greater than|above)\s*` + signedRuleAmount + `\s*%?\s+and\s+(less than or equal to|less than|at most|below)\s*` + signedRuleAmount + `\s*%?`)
var gdpBoundaryRule = regexp.MustCompile(`(?i)if the reported value falls exactly between two brackets, then this market will resolve to the higher range bracket\.`)
var gdpAnnualLevels = regexp.MustCompile(`(?i)from the annual level in (20[0-9]{2}) to the annual level in (20[0-9]{2})`)
var gdpAdvanceFallback = regexp.MustCompile(`(?i)if the advance estimate is not released, this market will resolve based on the first officially published figure for real GDP for the specified quarter`)
var gdpQuarterFallback = regexp.MustCompile(`(?i)if no official estimate is released by the date the next quarter['’]s advanced? estimate is scheduled to be published, this market will resolve based on the most recent previous figure released by the BEA\.`)
var gdpAdvanceRevision = regexp.MustCompile(`(?i)(?:any revisions to GDP report data|any revisions to this figure) made after the release of the advance estimate will not be considered for this market['’]s resolution\.`)
var gdpExpiryPolicy = regexp.MustCompile(`(?i)expire at the first 10:00 AM following the release of the data for Q[1-4] (?:of )?20[0-9]{2}, or 3 months following that expected date of data release\.`)

type gdpPredicate struct{ kind, op, lo, hi, inclusion string }

func gdpText(text string) string {
	text = strings.ReplaceAll(text, "**", "")
	text = regexp.MustCompile(`(?i)\bmore than\b`).ReplaceAllString(text, "greater than")
	// Negation of an adjustment convention is not negation of the predicate.
	text = regexp.MustCompile(`(?i)not seasonally adjusted`).ReplaceAllString(text, "unadjusted")
	return text
}
func parseGDPOutcome(text string, label bool) gdpPredicate {
	normalized := gdpText(text)
	if negationPattern.MatchString(normalized) || unsupportedPolicyContext.MatchString(normalized) {
		return gdpPredicate{}
	}
	if regexp.MustCompile(`(?i)\bdecreases? by\b`).MatchString(normalized) {
		matches := gdpDecline.FindAllStringSubmatch(normalized, -1)
		if len(matches) != 1 || len(signedRuleThreshold.FindAllString(normalized, -1)) != 1 {
			return gdpPredicate{}
		}
		found := gdpDecline.FindStringIndex(normalized)
		if !completeNumber(normalized, found[1]) {
			return gdpPredicate{}
		}
		value, ok := signedAmount(matches[0][2])
		if !ok || strings.HasPrefix(value, "-") {
			return gdpPredicate{}
		}
		if value != "0" {
			value = "-" + value
		}
		op := "lt"
		if strings.EqualFold(matches[0][1], "at least") || strings.Contains(strings.ToLower(matches[0][1]), "equal") {
			op = "lte"
		}
		return gdpPredicate{"threshold", op, value, "", ""}
	}
	explicit := gdpExplicitRange.FindAllStringSubmatch(normalized, -1)
	if len(explicit) == 1 {
		if len(signedRuleThreshold.FindAllString(normalized, -1)) != 2 || !completeNumber(normalized, gdpExplicitRange.FindStringIndex(normalized)[1]) {
			return gdpPredicate{}
		}
		lo, a := signedAmount(explicit[0][2])
		hi, b := signedAmount(explicit[0][4])
		if !a || !b || !orderedGDPBounds(lo, hi) {
			return gdpPredicate{}
		}
		lower, upper := "exclusive", "exclusive"
		if strings.Contains(strings.ToLower(explicit[0][1]), "equal") || strings.EqualFold(explicit[0][1], "at least") {
			lower = "inclusive"
		}
		if strings.Contains(strings.ToLower(explicit[0][3]), "equal") || strings.EqualFold(explicit[0][3], "at most") {
			upper = "inclusive"
		}
		return gdpPredicate{"range", "between", lo, hi, "lower_" + lower + "_upper_" + upper}
	}
	ranges := gdpRange.FindAllStringSubmatch(normalized, -1)
	if len(ranges) == 0 && label {
		ranges = gdpLabelRange.FindAllStringSubmatch(normalized, -1)
	}
	if len(ranges) == 1 {
		if len(signedRuleThreshold.FindAllString(normalized, -1)) > 0 || len(signedRuleSymbol.FindAllString(normalized, -1)) > 0 {
			return gdpPredicate{}
		}
		if found := gdpRange.FindStringIndex(normalized); found != nil && !completeNumber(normalized, found[1]) {
			return gdpPredicate{}
		}
		lo, a := signedAmount(ranges[0][1])
		hi, b := signedAmount(ranges[0][2])
		if a && b && orderedGDPBounds(lo, hi) {
			return gdpPredicate{"range", "between", lo, hi, ""}
		}
		return gdpPredicate{}
	}
	if len(ranges) > 1 || len(explicit) > 1 {
		return gdpPredicate{}
	}
	kind, op, lo, hi := rulePredicate(normalized)
	return gdpPredicate{kind, op, lo, hi, ""}
}
func decimalGDP(s string) (*big.Rat, bool) { return new(big.Rat).SetString(s) }
func orderedGDPBounds(lo, hi string) bool {
	a, aok := decimalGDP(lo)
	b, bok := decimalGDP(hi)
	return aok && bok && a.Cmp(b) < 0
}
func gdpQuarters(text string) map[string]bool {
	result := map[string]bool{}
	for _, m := range gdpQuarter.FindAllStringSubmatch(text, -1) {
		result[m[2]+"-Q"+m[1]] = true
	}
	names := map[string]string{"first": "1", "second": "2", "third": "3", "fourth": "4"}
	for _, m := range gdpNamedQuarter.FindAllStringSubmatch(text, -1) {
		result[m[2]+"-Q"+names[strings.ToLower(m[1])]] = true
	}
	return result
}
func oneGDPValue(values map[string]bool) (string, string) {
	if len(values) == 0 {
		return "", "unresolved"
	}
	if len(values) > 1 {
		return "", "conflict"
	}
	for value := range values {
		return value, "documented"
	}
	return "", "unresolved"
}
func describeGDP(c Contract, s *RuleSpec) {
	first := strings.Split(c.RulesPrimary, "\n\n")[0]
	if !gdpName.MatchString(c.Title+" "+first) || !gdpGrowthContext.MatchString(gdpText(c.Title+" "+first)) {
		return
	}
	set := func(key, value string, ev ...string) { s.Fields[key] = documented(value, ev...) }
	conflict := func(key string, ev ...string) {
		s.Fields[key] = RuleField{Status: "conflict", Evidence: []string{}}
		f := s.Fields[key]
		for _, text := range ev {
			if text != "" {
				f.Evidence = append(f.Evidence, excerpt(text))
			}
		}
		s.Fields[key] = f
	}
	set("event", "gdp_growth", c.Title, first)
	set("measurement", "gdp_percent_change", c.Title, first)
	set("unit", "")
	if strings.Contains(c.Title+" "+c.OutcomeLabel, "%") || regexp.MustCompile(`(?i)\bpercent(?:age)?\b`).MatchString(first) {
		set("unit", "percent", c.Title, first, c.OutcomeLabel)
	}
	s.RequiredOrdinary = append(s.RequiredOrdinary, "gdp_price_basis", "gdp_annualization", "seasonal_adjustment", "estimate_release", "gdp_jurisdiction")
	set("gdp_jurisdiction", "")
	if regexp.MustCompile(`(?i)(?:\b(?:US|United States)\b|U\.S\.)`).MatchString(c.Title + " " + first) {
		set("gdp_jurisdiction", "us", c.Title, first)
	}
	// Price basis comes only from ordinary-measure wording. A real-GDP fallback
	// does not prove that an unspecified ordinary GDP measure is real.
	basis := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?i)\b(real|nominal)\s+(?:GDP|gross domestic product)\b`).FindAllStringSubmatch(gdpText(c.Title+" "+first), -1) {
		basis[strings.ToLower(m[1])] = true
	}
	if regexp.MustCompile(`(?i)\b(?:real or nominal|nominal or real|not real|not nominal)\b`).MatchString(first) {
		basis = map[string]bool{}
	}
	value, status := oneGDPValue(basis)
	set("gdp_price_basis", value, c.Title, first)
	if status == "conflict" {
		conflict("gdp_price_basis", c.Title, first)
	}
	set("seasonal_adjustment", "")
	adjustment := strings.ToLower(first)
	negative := strings.Contains(adjustment, "not seasonally adjusted") || strings.Contains(adjustment, "seasonally unadjusted")
	positive := strings.Contains(strings.ReplaceAll(adjustment, "not seasonally adjusted", ""), "seasonally adjusted")
	if negative && positive {
		conflict("seasonal_adjustment", first)
	} else if negative {
		set("seasonal_adjustment", "unadjusted", first)
	} else if positive {
		set("seasonal_adjustment", "adjusted", first)
	}
	set("gdp_annualization", "")
	if strings.Contains(adjustment, "annualized") {
		if strings.Contains(adjustment, "not annualized") {
			set("gdp_annualization", "not_annualized", first)
		} else {
			set("gdp_annualization", "annualized", first)
		}
	}
	// Annual observation year and the publication's Q4 are different concepts.
	annual := strings.Contains(strings.ToLower(c.RulesPrimary), "relevant data will be the full-year real gdp growth rate") || regexp.MustCompile(`(?i)\bfull[- ]year (?:real |nominal )?GDP growth`).MatchString(first)
	set("reference_period", "")
	set("gdp_period_basis", "")
	s.RequiredOrdinary = append(s.RequiredOrdinary, "gdp_period_basis")
	if annual {
		years := map[string]bool{}
		for _, pattern := range []*regexp.Regexp{gdpAnnualTitle, gdpAnnualTarget} {
			for _, m := range pattern.FindAllStringSubmatch(c.Title+" "+first, -1) {
				years[m[1]] = true
			}
		}
		v, st := oneGDPValue(years)
		set("reference_period", v, c.Title, first)
		set("gdp_period_basis", "annual", c.RulesPrimary)
		if st == "conflict" || len(gdpQuarters(c.Title)) > 0 {
			conflict("reference_period", c.Title, first)
		}
		if m := gdpAnnualLevels.FindStringSubmatch(c.RulesPrimary); len(m) > 0 && v == m[2] {
			set("gdp_annualization", "annual_level_change", m[0])
		}
	} else {
		quarters := gdpQuarters(c.Title + " " + first)
		// Secondary rules may explicitly identify the target data period, but no
		// year/quarter is derived from an event ticker or a trading timestamp.
		if !unsupportedPolicyContext.MatchString(c.RulesSecondary) {
			for q := range gdpQuarters(c.RulesSecondary) {
				quarters[q] = true
			}
		}
		v, st := oneGDPValue(quarters)
		set("reference_period", v, c.Title, first, c.RulesSecondary)
		if v != "" {
			set("gdp_period_basis", "quarterly", c.Title, first, c.RulesSecondary)
		}
		if st == "conflict" {
			conflict("reference_period", c.Title, first, c.RulesSecondary)
		}
	}
	set("estimate_release", "")
	releases := map[string]bool{}
	estimatePhrases := regexp.MustCompile(`(?i)\b(?:advance|second|third)(?:\s+or\s+(?:advance|second|third))*\s+estimates?\b`)
	for _, phrase := range estimatePhrases.FindAllString(first, -1) {
		for _, name := range []string{"advance", "second", "third"} {
			if regexp.MustCompile(`(?i)\b` + name + `\b`).MatchString(phrase) {
				releases[name] = true
			}
		}
	}
	value, status = oneGDPValue(releases)
	if status == "documented" {
		set("estimate_release", value, first)
	} // Alternatives remain unresolved.
	set("resolution_source", "")
	sourceText := first + " " + c.ResolutionSource
	if regexp.MustCompile(`(?i)\b(?:BEA|Bureau of Economic Analysis)\b`).MatchString(sourceText) || strings.Contains(c.RulesPrimary, "https://www.bea.gov/data/gdp/gross-domestic-product") {
		set("resolution_source", "bea_gdp", first, c.ResolutionSource, "https://www.bea.gov/data/gdp/gross-domestic-product")
		if c.ResolutionSource != "" {
			u, e := url.Parse(c.ResolutionSource)
			if e != nil || strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") != "bea.gov" {
				conflict("resolution_source", first, c.ResolutionSource)
			}
		}
	}
	set("observation_event", "")
	if s.Fields["estimate_release"].Status == "documented" {
		set("observation_event", "gdp_estimate_for_target_period", first)
	}
	predicates := map[string][]string{}
	inclusions := map[string]bool{}
	for _, source := range []struct {
		text  string
		label bool
	}{{first, false}, {c.Title, false}, {c.YesLabel, false}, {c.OutcomeLabel, true}} {
		p := parseGDPOutcome(source.text, source.label)
		if p.kind == "" {
			continue
		}
		key := strings.Join([]string{p.kind, p.op, p.lo, p.hi}, "|")
		predicates[key] = append(predicates[key], source.text)
		if p.inclusion != "" {
			inclusions[p.inclusion] = true
		}
	}
	for _, key := range []string{"outcome_kind", "comparator", "lower_threshold", "upper_threshold"} {
		set(key, "")
	}
	// Reset requirements left by an unsupported generic range. Re-add them only
	// for a GDP range actually recognized here.
	filtered := []string{}
	for _, key := range s.RequiredOrdinary {
		if key != "upper_threshold" && key != "range_endpoint_inclusion" {
			filtered = append(filtered, key)
		}
	}
	s.RequiredOrdinary = filtered
	if len(predicates) == 1 {
		for v, ev := range predicates {
			parts := strings.Split(v, "|")
			for i, key := range []string{"outcome_kind", "comparator", "lower_threshold", "upper_threshold"} {
				set(key, parts[i], ev...)
			}
			if parts[0] == "range" {
				s.RequiredOrdinary = append(s.RequiredOrdinary, "upper_threshold", "range_endpoint_inclusion")
				inc, st := oneGDPValue(inclusions)
				set("range_endpoint_inclusion", inc, ev...)
				if st == "conflict" {
					conflict("range_endpoint_inclusion", ev...)
				}
			}
		}
	} else if len(predicates) > 1 {
		for _, key := range []string{"outcome_kind", "comparator", "lower_threshold"} {
			conflict(key, first, c.Title, c.YesLabel, c.OutcomeLabel)
		}
		// A strict/inclusive disagreement need not erase the common numeric
		// boundary. Retain only facts shared by both supported readings; the
		// comparator stays conflicted and cannot approve either interpretation.
		if threshold, evidence, ok := sharedGDPBoundary(predicates); ok {
			set("outcome_kind", "threshold", evidence...)
			set("lower_threshold", threshold, evidence...)
		}
	}
	p := parseGDPOutcome(first, false)
	hasComparison := signedRuleThreshold.MatchString(gdpText(first)) || signedRuleSymbol.MatchString(first) || regexp.MustCompile(`(?i)\b(?:between|from)\s*[-$0-9]`).MatchString(first)
	if negationPattern.MatchString(gdpText(first)) || unsupportedPolicyContext.MatchString(first) || (p.kind == "" && hasComparison) {
		for _, key := range []string{"outcome_kind", "comparator", "lower_threshold"} {
			set(key, "")
		}
	}
	if gdpBoundaryRule.MatchString(c.RulesPrimary) {
		set("boundary_assignment_policy", "shared_boundary_to_higher_bracket", gdpBoundaryRule.FindString(c.RulesPrimary))
		set("boundary_reconciliation", "")
		s.RequiredOrdinary = append(s.RequiredOrdinary, "boundary_reconciliation")
	}
	if m := gdpAdvanceRevision.FindString(c.RulesPrimary); m != "" {
		set("revisions", "exclude_after_advance_release", m)
	}
	if m := gdpAdvanceFallback.FindString(c.RulesPrimary); m != "" {
		set("missing_advance_policy", "first_official_estimate_for_target_quarter", m)
	} else {
		set("missing_advance_policy", "")
	}
	if m := gdpQuarterFallback.FindString(c.RulesPrimary); m != "" {
		set("missing_data_deadline", "next_quarter_advance_release:last_previous_figure", m)
	}
	if m := gdpExpiryPolicy.FindString(c.RulesSecondary); m != "" {
		set("settlement_timing_policy", "first_10am_after_release_or_three_months", m)
	} else {
		set("settlement_timing_policy", "")
	}
	// Deterministic requirements also make before/after audit output stable.
	sort.Strings(s.RequiredOrdinary)
}

// sharedGDPBoundary supports only two readings that differ at equality. It
// does not reconcile opposite directions, distinct thresholds or ranges.
func sharedGDPBoundary(predicates map[string][]string) (string, []string, bool) {
	if len(predicates) != 2 {
		return "", nil, false
	}
	keys := make([]string, 0, 2)
	for key := range predicates {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	a, b := strings.Split(keys[0], "|"), strings.Split(keys[1], "|")
	if len(a) != 4 || len(b) != 4 || a[0] != "threshold" || b[0] != "threshold" || a[2] == "" || a[2] != b[2] || a[3] != "" || b[3] != "" {
		return "", nil, false
	}
	if !((a[1] == "gte" && b[1] == "gt") || (a[1] == "lte" && b[1] == "lt")) {
		return "", nil, false
	}
	evidence := append([]string{}, predicates[keys[0]]...)
	evidence = append(evidence, predicates[keys[1]]...)
	return a[2], evidence, true
}
