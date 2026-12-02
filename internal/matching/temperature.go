package matching

import (
	"math/big"
	"regexp"
	"strings"
)

var temperatureStation = regexp.MustCompile(`\b(K[A-Z]{3}|CLI[A-Z]{2,4})\b`)
var temperatureRange = regexp.MustCompile(`(?i)\bbetween\s+(-?[0-9]+)\s*[-–]\s*(-?[0-9]+)\s*°`)

// These narrow patterns recognize explicit weather wording. Product-code aliases
// are limited to verified NWS identifiers: CLINYC is Central Park (KNYC), and
// CLIMDW is Chicago-Midway (KMDW). Other CLI codes remain unknown.
func extractTemperature(c Contract, f *Facts) {
	if !strings.Contains(strings.ToLower(c.Title+" "+c.RulesPrimary), "temperature") {
		return
	}
	first := strings.Split(c.RulesPrimary, "\n\n")[0]
	stations := map[string]bool{}
	for _, s := range temperatureStation.FindAllString(first, -1) {
		switch s {
		case "CLINYC":
			s = "KNYC"
		case "CLIMDW":
			s = "KMDW"
		default:
			if strings.HasPrefix(s, "CLI") {
				continue
			}
		}
		stations[s] = true
	}
	if len(stations) == 1 {
		for s := range stations {
			f.Station = s
		}
		f.Evidence["observation_station"] = first
	} else {
		f.Unknown = append(f.Unknown, "observation station")
	}
	rules := strings.ToLower(c.RulesPrimary)
	// Resolve only an explicit primary-source declaration, not an incidental
	// mention of another provider in examples or the fallback ladder.
	if strings.Contains(rules, "according to the weather company") {
		f.Source = "weather.com"
		f.Evidence["resolution_source"] = first
	} else if strings.Contains(rules, "the resolution source for this market will be the routine observations") && strings.Contains(rules, "https://aviationweather.gov/") {
		f.Source = "aviationweather.gov"
		f.Evidence["resolution_source"] = c.RulesPrimary
	}
	if strings.Contains(rules, "hourly temperature remark of any routine (metar)") && strings.Contains(rules, "highest temperature") {
		f.Measurement = "routine_metar_maximum"
		f.Evidence["measurement"] = c.RulesPrimary
	}
	// Match only one explicit degree-delimited interval in the title; example
	// values buried in long settlement rules are not the outcome boundaries.
	matches := temperatureRange.FindAllStringSubmatch(c.Title, -1)
	if f.Kind == "" && len(matches) == 1 {
		// Signed ranges need a separate parser. Leaving them unknown is safer than
		// dropping the minus sign through a positive-amount regular expression.
		if !strings.HasPrefix(matches[0][1], "-") && !strings.HasPrefix(matches[0][2], "-") {
			lo, a := normalizedAmount(matches[0][1])
			hi, b := normalizedAmount(matches[0][2])
			x, _ := new(big.Rat).SetString(lo)
			y, _ := new(big.Rat).SetString(hi)
			if a && b && x != nil && y != nil && x.Cmp(y) < 0 {
				f.Kind = "range"
				f.Direction = "between"
				f.Lower = lo
				f.Upper = hi
				f.Evidence["predicate"] = "title: " + matches[0][0]
			}
		}
	}
	// Extract runs the generic unknown list after these fields are populated.
}
