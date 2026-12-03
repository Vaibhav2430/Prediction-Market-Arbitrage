package matching

import (
	"context"
	"strings"
	"testing"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

func nbaFixtures() (models.Market, kalshi.Market) {
	p := models.Market{ID: "123", Question: "Jazz vs. Trail Blazers", SportsMarketType: "moneyline", ConditionID: "condition", EndDate: "2026-12-04T03:00:00Z", Description: "In the upcoming NBA game between Jazz and Trail Blazers, originally scheduled for Thursday, December 3, 2026 at 10:00 PM ET (as of creation of the first market related to the event):\nIf the Jazz win, the market will resolve to \"Jazz\". If the Trail Blazers win, the market will resolve to \"Trail Blazers\". The result includes any overtime periods.", Outcomes: []models.Outcome{{Name: "Jazz", TokenID: "11"}, {Name: "Trail Blazers", TokenID: "22"}}}
	k := kalshi.Market{Ticker: "KXNBAGAME-26DEC03UTAPOR-UTA", EventTicker: "KXNBAGAME-26DEC03UTAPOR", Title: "Utah wins", YesSubtitle: "Utah", RulesPrimary: "If Utah wins the Utah vs Portland Pro Basketball game originally scheduled for Dec 3, 2026, then the market resolves to Yes."}
	return p, k
}
func TestNBAOrientationUsesLabelsAndKeepsAssets(t *testing.T) {
	p, k := nbaFixtures()
	p.Outcomes[0], p.Outcomes[1] = p.Outcomes[1], p.Outcomes[0]
	pc, ok := FromNBAPolymarket(p)
	kc, kok := FromNBAKalshi(k)
	if !ok || !kok {
		t.Fatal("fixtures unsupported")
	}
	pairs, _, _, e := FindDetailed(context.Background(), []Contract{pc}, []Contract{kc}, Options{Threshold: .45, Top: 5, RulesFirst: true})
	if e != nil || len(pairs) != 1 {
		t.Fatalf("%+v %v", pairs, e)
	}
	m := pairs[0].Polymarket.NBA.Mapping
	if m.SelectedTeam != "UTA" || m.SelectedAsset != "11" || m.SelectedLabel != "Jazz" || m.OpponentAsset != "22" || pairs[0].Status != "needs_review" {
		t.Fatal(m)
	}
	if pairs[0].Polymarket.Title != p.Question {
		t.Fatal("raw title replaced")
	}
	if _, ok := FromPolymarket(p); ok {
		t.Fatal("team outcomes leaked into literal YES/NO path")
	}
	if !strings.Contains(strings.Join(pairs[0].Warnings, " "), "cancellation") {
		t.Fatal("missing sports review warning")
	}
}
func TestNBAUnsupportedAndAmbiguousLabels(t *testing.T) {
	base, _ := nbaFixtures()
	for _, mutate := range []func(*models.Market){
		func(p *models.Market) { p.SportsMarketType = "spreads" },
		func(p *models.Market) {
			p.Description = strings.ReplaceAll(p.Description, `resolve to "Jazz"`, `resolve to "Trail Blazers"`)
		},
		func(p *models.Market) { p.Question = "1H Jazz vs. Trail Blazers" },
		func(p *models.Market) { p.Outcomes = append(p.Outcomes, models.Outcome{Name: "Draw", TokenID: "33"}) },
		func(p *models.Market) {
			p.Outcomes = []models.Outcome{{Name: "Los Angeles", TokenID: "11"}, {Name: "Jazz", TokenID: "22"}}
		},
		func(p *models.Market) {
			p.Outcomes = []models.Outcome{{Name: "Jazz", TokenID: "11"}, {Name: "Trail Blazers", TokenID: "11"}}
		},
		func(p *models.Market) {
			p.Outcomes = []models.Outcome{{Name: "Jazz"}, {Name: "Trail Blazers", TokenID: "22"}}
		},
		func(p *models.Market) { p.Description = "NBA playoffs winner, not a specific game" },
	} {
		p := base
		mutate(&p)
		if _, ok := FromNBAPolymarket(p); ok {
			t.Fatal("unsupported market accepted", p)
		}
	}
	if nbaTeam("Los Angeles") != "" || nbaTeam("Los Angeles C") != "LAC" || nbaTeam("Los Angeles L") != "LAL" {
		t.Fatal("ambiguous LA alias")
	}
}
func TestNBAIdentityAndExceptionConflicts(t *testing.T) {
	p, k := nbaFixtures()
	pc, _ := FromNBAPolymarket(p)
	kc, _ := FromNBAKalshi(k)
	for _, tc := range []struct{ field, value, reason string }{{"date", "2026-12-04", "nba_game_date"}, {"teams", "BOS/UTA", "nba_teams"}, {"overtime", "excluded", "nba_overtime"}} {
		copy := *kc.NBA
		other := kc
		other.NBA = &copy
		switch tc.field {
		case "date":
			copy.Date = tc.value
		case "teams":
			copy.Teams = tc.value
		case "overtime":
			pc.NBA.Overtime = "included"
			copy.Overtime = tc.value
		}
		_, n, stats, e := FindDetailed(context.Background(), []Contract{pc}, []Contract{other}, Options{Threshold: .45, Top: 5, RulesFirst: true})
		if e != nil || n != 0 || stats.RejectionReasons[tc.reason] != 1 {
			t.Fatal(tc, stats, e)
		}
	}
	p.Description += " If no result, this market will resolve 50-50."
	k.RulesSecondary = "If cancelled, all markets will resolve to a fair price."
	pc, _ = FromNBAPolymarket(p)
	kc, _ = FromNBAKalshi(k)
	_, n, stats, _ := FindDetailed(context.Background(), []Contract{pc}, []Contract{kc}, Options{Threshold: .45, Top: 5, RulesFirst: true})
	if n != 0 || stats.RejectionReasons["nba_no_result_policy"] != 1 {
		t.Fatal(stats)
	}
}
func TestNBADoubleheaderIsWithheld(t *testing.T) {
	p, k := nbaFixtures()
	pc, _ := FromNBAPolymarket(p)
	kc, _ := FromNBAKalshi(k)
	duplicate := pc
	duplicate.ID = "456"
	_, n, stats, _ := FindDetailed(context.Background(), []Contract{pc, duplicate}, []Contract{kc}, Options{Threshold: .45, Top: 5, RulesFirst: true})
	if n != 0 || stats.RejectionReasons["nba_ambiguous_game"] != 2 {
		t.Fatal(stats)
	}
	k.EventTicker = "KXNBAGAME-26DEC03UTAPORSECOND"
	other, _ := FromNBAKalshi(k)
	if !AmbiguousNBAGames([]Contract{kc, other})[NBAIdentity(kc)] {
		t.Fatal("two events same date merged")
	}
}
