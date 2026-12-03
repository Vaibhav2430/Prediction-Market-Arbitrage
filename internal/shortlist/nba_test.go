package shortlist

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

type nbaGamma struct{ m models.Market }

func (g nbaGamma) FetchMarket(context.Context, string) (models.Market, error) { return g.m, nil }

type nbaKal struct{ m kalshi.Market }

func (k nbaKal) FetchMarket(context.Context, string) (kalshi.Market, error) { return k.m, nil }
func (k nbaKal) FetchRuleSources(context.Context, string) (kalshi.RuleSources, error) {
	return kalshi.RuleSources{EventTicker: k.m.EventTicker, SeriesTicker: "KXNBAGAME", TermsURL: "https://assets.kalshi.com/contract_terms/NBA.pdf"}, nil
}

type nbaTerms struct{}

func (nbaTerms) Read(context.Context, string) ([]byte, error) { return []byte("%PDF-test terms"), nil }
func TestNBARuleCaptureBindsMappingAndRejectsChangedAssets(t *testing.T) {
	pm := models.Market{ID: "123", ConditionID: "condition", Question: "Jazz vs. Trail Blazers", SportsMarketType: "moneyline", Description: "In the upcoming NBA game between Jazz and Trail Blazers, originally scheduled for December 3, 2026 at 10:00 PM ET:\nIf the Jazz win, the market will resolve to \"Jazz\". If the Trail Blazers win, the market will resolve to \"Trail Blazers\".", Outcomes: []models.Outcome{{Name: "Jazz", TokenID: "11"}, {Name: "Trail Blazers", TokenID: "22"}}}
	km := kalshi.Market{Ticker: "KXNBAGAME-26DEC03UTAPOR-UTA", EventTicker: "KXNBAGAME-26DEC03UTAPOR", YesSubtitle: "Utah", RulesPrimary: "If Utah wins the Utah vs Portland Pro Basketball game originally scheduled for Dec 3, 2026, then the market resolves to Yes."}
	pc, _ := matching.FromNBAPolymarket(pm)
	pc = matching.OrientNBAPolymarket(pc, "UTA")
	p := Pair{ID: "nba", Family: "sports_game", PolymarketID: "123", KalshiTicker: km.Ticker, Relation: "same", NBAMapping: pc.NBA.Mapping}
	s, e := captureNBA(context.Background(), p, nbaGamma{pm}, nbaKal{km}, nbaTerms{})
	if e != nil || s.Outcomes[0].Name != "Jazz" || s.Outcomes[0].AssetID != "11" {
		t.Fatal(s, e)
	}
	fingerprint := EvidenceFingerprint(p, &s, nil, nil)
	cfg := Config{Version: 1, Scope: "NBA test", Pairs: []Pair{p}}
	b, _ := json.Marshal(cfg)
	if _, e := Read(strings.NewReader(string(b))); e != nil {
		t.Fatal(e)
	}
	p.NBAMapping = &matching.NBAOutcomeMapping{SelectedTeam: "UTA", SelectedLabel: "Jazz", SelectedAsset: "99", OpponentTeam: "POR", OpponentLabel: "Trail Blazers", OpponentAsset: "22"}
	if _, e := captureNBA(context.Background(), p, nbaGamma{pm}, nbaKal{km}, nbaTerms{}); e == nil {
		t.Fatal("changed asset accepted")
	}
	if EvidenceFingerprint(p, &s, nil, nil) == fingerprint {
		t.Fatal("mapping omitted from fingerprint")
	}
	cfg.Pairs[0].NBAMapping = nil
	b, _ = json.Marshal(cfg)
	if _, e := Read(strings.NewReader(string(b))); e == nil {
		t.Fatal("sports mapping omitted")
	}
	cfg.Pairs[0] = p
	cfg.Pairs[0].Relation = "inverted"
	b, _ = json.Marshal(cfg)
	if _, e := Read(strings.NewReader(string(b))); e == nil {
		t.Fatal("contradictory mapping relation accepted")
	}
}
