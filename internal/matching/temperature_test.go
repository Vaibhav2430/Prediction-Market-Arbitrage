package matching

import (
	"context"
	"strings"
	"testing"
)

func TestExplicitTemperatureStationAndSourceExtraction(t *testing.T) {
	p := Contract{Title: "Highest temperature between 44-45°F on December 2?", RulesPrimary: "Highest temperature at LaGuardia Airport (KLGA).\n\nThe resolution source for this market will be the routine observations at https://aviationweather.gov/api/data/metar"}
	k := Contract{Title: "Highest temperature between 44-45° on December 2?", RulesPrimary: "Maximum temperature at CLINYC according to The Weather Company."}
	a, b := Extract(p), Extract(k)
	if a.Station != "KLGA" || b.Station != "KNYC" || a.Source != "aviationweather.gov" || b.Source != "weather.com" || a.Lower != "44" || b.Upper != "45" {
		t.Fatalf("%+v %+v", a, b)
	}
	if !strings.Contains(strings.Join(Conflicts(a, b), ","), "observation_station") {
		t.Fatal("station conflict missed")
	}
	k.RulesPrimary = "Maximum temperature at CLIZZZ according to The Weather Company."
	if Extract(k).Station != "" {
		t.Fatal("unverified CLI alias inferred")
	}
	p.RulesPrimary = "Temperature at KLGA or KJFK."
	if Extract(p).Station != "" {
		t.Fatal("ambiguous station picked")
	}
}
func TestRulesFirstRetainsBoundedRejectionExamples(t *testing.T) {
	p := Contract{ID: "1", Title: "Bitcoin above $100", RulesPrimary: "Binance", ResolutionSource: "https://binance.com"}
	k := Contract{ID: "K", Title: "Different wording", RulesPrimary: "CF Benchmarks BRTI"}
	pairs, total, stats, e := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{Threshold: .9, Top: 1, RulesFirst: true})
	if e != nil || len(pairs) != 0 || total != 0 || stats.ComparedPairs != 1 || stats.RejectedPairs != 1 || len(stats.RejectionExamples) != 1 {
		t.Fatalf("%+v %v", stats, e)
	}
	ks := []Contract{}
	for i := 0; i < 30; i++ {
		ks = append(ks, k)
	}
	_, _, stats, e = FindDetailed(context.Background(), []Contract{p}, ks, Options{Threshold: .9, Top: 1, RulesFirst: true})
	if e != nil || stats.RejectedPairs != 30 || len(stats.RejectionExamples) != 20 {
		t.Fatal(stats, e)
	}
}

func TestUnicodeThresholdsAndMonthlyPeriodsRejectLiveFalseCandidates(t *testing.T) {
	for _, test := range []struct{ text, direction, value string }{{"Unemployment ≤3.8%", "lte", "3.8"}, {"Unemployment ≥4.1%", "gte", "4.1"}, {"Inflation 3.3% or less", "lte", "3.3"}, {"Bitcoin > $54000", "gt", "54000"}} {
		kind, direction, value, _, _ := predicate(test.text)
		if kind != "threshold" || direction != test.direction || value != test.value {
			t.Fatalf("%q: %s %s %s", test.text, kind, direction, value)
		}
	}
	p := Contract{Title: "Will November 2026 unemployment be ≤3.8%?", RulesPrimary: "Seasonally adjusted unemployment rate for November 2026."}
	k := Contract{Title: "Will unemployment be above 3.7% in November?", RulesPrimary: "If unemployment is above 3.7% in November 2026 then Yes."}
	a, b := Extract(p), Extract(k)
	if a.Observation.Day != 0 || a.ObservationPeriod != "2026-11" || b.ObservationPeriod != "2026-11" {
		t.Fatalf("month/year misparsed as a day: %+v %+v", a, b)
	}
	if !strings.Contains(strings.Join(Conflicts(a, b), ","), "threshold") {
		t.Fatal("different thresholds retained")
	}
	k.RulesPrimary = "If unemployment is above 3.8% in December 2026 then Yes."
	k.Title = "Unemployment in December 2026"
	if !strings.Contains(strings.Join(Conflicts(a, Extract(k)), ","), "observation_period") {
		t.Fatal("different monthly periods retained")
	}
}

func TestExactPercentAndRangeCannotMasqueradeAsThreshold(t *testing.T) {
	p := Contract{Title: "Will the November 2026 unemployment rate be 3.9%?"}
	k := Contract{Title: "Will unemployment be above 3.9% in November 2026?"}
	a, b := Extract(p), Extract(k)
	if a.Kind != "exact" || a.Direction != "eq" || !strings.Contains(strings.Join(Conflicts(a, b), ","), "contract_type") {
		t.Fatalf("%+v %+v", a, b)
	}
	kind, _, lo, hi, _ := predicate("Unemployment between 3.8-3.9%?")
	if kind != "range" || lo != "3.8" || hi != "3.9" {
		t.Fatal(kind, lo, hi)
	}
	if kind, _, _, _, _ := predicate("Unemployment between 4.0-3.9%?"); kind != "" {
		t.Fatal("reversed interval inferred")
	}
}
