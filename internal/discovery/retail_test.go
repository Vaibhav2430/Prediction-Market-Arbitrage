package discovery

import (
	"context"
	"testing"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
)

func TestRetailFamilyGuardRequiresAnAggregateUSSubject(t *testing.T) {
	for _, title := range []string{
		"Will United States retail sales MoM for November 2026 be above 0.6%?",
		"US retail sales growth in November 2026?",
		"Will U.S. retail and food services sales grow in November?",
	} {
		if !retailSalesSupported(matching.Contract{Title: title}) {
			t.Fatal("retail subject omitted", title)
		}
	}
	if !retailSalesSupported(matching.Contract{Title: "November release", RulesPrimary: "If the United States retail sales MoM for November 2026 is above 0.6%, then Yes."}) {
		t.Fatal("explicit primary-rule subject omitted")
	}
	for _, title := range []string{
		"Bruno Retailleau drops out of French presidential election by December?",
		"US approves NVIDIA Blackwell sales to China by December?",
		"Will US retail jobs added this holiday season exceed 500,000?",
		"China retail sales YoY for November 2026?",
		"Will Walmart US retail sales rise?",
		"How much will Coinbase token sales raise?",
	} {
		if retailSalesSupported(matching.Contract{Title: title, RulesPrimary: "Commentary mentions US retail sales data."}) {
			t.Fatal("unrelated subject counted as retail", title)
		}
	}
}

func TestRetailDiscoveryFiltersBothVenuesWithoutApprovingUnknownRules(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	cfg.Profiles[0] = Profile{ID: "retail-sales", Family: "retail_sales_release", Query: "retail", Series: []string{"KXUSRETAIL"}}
	o.ExactRules = true
	p := g.page.Markets[0]
	p.ID = "retail"
	p.Question = "Will US retail sales MoM for November 2026 be above 0.6%?"
	p.Description = "If the United States retail sales MoM for November 2026 is above 0.6%, then Yes."
	g.page.Markets = append(g.page.Markets, p)
	m := k.page.Markets[0]
	m.Ticker = "RETAIL-1"
	m.Title, m.RulesPrimary = p.Question, p.Description
	k.page.Markets = append(k.page.Markets, m)
	r, err := Discover(context.Background(), cfg, tracked, g, k, o)
	if err != nil || r.Samples[0].PolymarketMarkets != 1 || r.Samples[0].KalshiMarkets != 1 || r.Samples[0].Unsupported != 2 || len(r.Queue) != 0 {
		t.Fatalf("unrelated results or missing rule facts entered the queue: %+v %v", r, err)
	}
	if r.Samples[0].Filters.RuleUnresolved != 1 {
		t.Fatal("unknown retail rules not retained as unresolved", r.Samples[0].Filters)
	}
}
