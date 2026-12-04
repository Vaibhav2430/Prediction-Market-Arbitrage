package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/shortlist"
)

type fakeGamma struct {
	page  polymarket.SearchPage
	err   error
	calls int
}

func (g *fakeGamma) SearchActiveMarkets(ctx context.Context, q string, limit, page int) (polymarket.SearchPage, error) {
	g.calls++
	return g.page, g.err
}

type fakeKalshi struct {
	page  kalshi.MarketPage
	err   error
	calls int
}

func (k *fakeKalshi) FetchOpenMarkets(ctx context.Context, limit int, cursor, series string) (kalshi.MarketPage, error) {
	k.calls++
	return k.page, k.err
}
func fixture() (Config, shortlist.Config, *fakeGamma, *fakeKalshi, Options) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cfg := Config{Version: 1, Profiles: []Profile{{ID: "test", Family: "test_family", Query: "Test event", Series: []string{"TEST"}}}}
	tracked := shortlist.Config{Version: 1, Scope: "Tests", Pairs: []shortlist.Pair{}}
	gamma := &fakeGamma{page: polymarket.SearchPage{Result: polymarket.Result{Markets: []models.Market{{ID: "123", Question: "Will candidate Alice win the election?", ConditionID: "condition", Description: "Official election rules", EndDate: now.Add(time.Hour).Format(time.RFC3339), EventIDs: []string{"55"}, QuestionID: "0x" + strings.Repeat("a", 64), Outcomes: []models.Outcome{{Name: "Yes", TokenID: "1"}, {Name: "No", TokenID: "2"}}}}}}}
	kal := &fakeKalshi{page: kalshi.MarketPage{Markets: []kalshi.Market{{Ticker: "TEST-1", EventTicker: "TEST", Title: "Will candidate Alice win the election?", RulesPrimary: "Official election rules", CloseTime: now.Add(time.Hour)}}}}
	opts := Options{Pages: 2, PageSize: 100, Events: 5, MaxMarkets: 200, Top: 5, Threshold: .45, Now: now, Horizon: 24 * time.Hour}
	return cfg, tracked, gamma, kal, opts
}
func TestDiscoveredPairRetainsProvenanceWithoutApproval(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 1 || r.Draft == nil || len(r.Draft.Pairs) != 1 {
		t.Fatalf("report=%+v err=%v", r, e)
	}
	p := r.Draft.Pairs[0]
	if p.EventIDs[0] != "55" || p.QuestionID != "0x"+strings.Repeat("a", 64) || p.Review != nil || r.Queue[0].Comparison.Status != "needs_review" {
		t.Fatal("provenance/approval changed", r)
	}
	if r.Queue[0].UnknownDetails == 0 {
		t.Fatal("missing rule facts became agreement")
	}
}
func TestTrackedPairDoesNotEnterNewQueue(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	tracked.Pairs = []shortlist.Pair{{PolymarketID: "123", KalshiTicker: "TEST-1"}}
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 0 || r.Draft != nil || r.Samples[0].Filters.TrackedPairs != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestSourceAndStationConflictsBeforeTextRanking(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	g.page.Markets[0].Question = "Highest temperature in NYC between 44-45°F on December 2?"
	g.page.Markets[0].Description = "Temperature at LaGuardia Airport (KLGA).\n\nThe resolution source for this market will be the routine observations at https://aviationweather.gov/api/data/metar"
	k.page.Markets[0].Title = "Unrelated weather title"
	k.page.Markets[0].RulesPrimary = "If the maximum temperature at New York City (CLINYC) is between 44-45° according to The Weather Company, then Yes."
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 0 || r.Samples[0].Filters.RejectedPairs != 1 || len(r.Samples[0].Filters.RejectionExamples) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	reasons := strings.Join(r.Samples[0].Filters.RejectionExamples[0].Reasons, ",")
	if !strings.Contains(reasons, "observation_station") || !strings.Contains(reasons, "resolution_source") {
		t.Fatal(reasons)
	}
}
func TestReportedDeadlineAndNonYesNoOmissionsAreVisible(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	m := g.page.Markets[0]
	m.ID = "999"
	m.Outcomes = []models.Outcome{{Name: "Alice"}, {Name: "Bob"}}
	g.page.Markets = append(g.page.Markets, m)
	m = g.page.Markets[0]
	m.ID = "888"
	m.EndDate = "2026-11-01T00:00:00Z"
	g.page.Markets = append(g.page.Markets, m)
	m.ID = "777"
	m.EndDate = "missing"
	g.page.Markets = append(g.page.Markets, m)
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || r.Samples[0].NonYesNo != 1 || r.Samples[0].OutsideWindow != 2 || len(r.Queue) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestPageCapsRepeatedCursorsAndErrorsDisclosed(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	g.page.HasMore = true
	k.page.Cursor = "repeat"
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || !r.Incomplete || g.calls != o.Pages || k.calls != o.Pages || len(r.Samples[0].Errors) == 0 || r.Samples[0].NextSearchPage != 3 {
		t.Fatalf("%+v %v", r, e)
	}
	cfg, tracked, g, k, o = fixture()
	g.err = fmt.Errorf("HTTP 429")
	r, e = Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || !r.Incomplete || len(r.Samples[0].Errors) == 0 || r.Draft != nil {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestMarketCapAndCancellationKeepCoverageHonest(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	m := g.page.Markets[0]
	m.ID = "124"
	g.page.Markets = append(g.page.Markets, m)
	o.MaxMarkets = 1
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || !r.Samples[0].Capped || len(r.Samples[0].Warnings) == 0 {
		t.Fatalf("%+v %v", r, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg, tracked, g, k, o = fixture()
	r, e = Discover(ctx, cfg, tracked, g, k, o)
	if e != nil || !r.Incomplete || len(r.Queue) != 0 || g.calls != 0 || k.calls != 0 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestDuplicateProfilesDoNotDuplicateQueue(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	p := cfg.Profiles[0]
	p.ID = "test-2"
	cfg.Profiles = append(cfg.Profiles, p)
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestConfigValidationAndBounds(t *testing.T) {
	cfg, _, _, _, o := fixture()
	b, _ := json.Marshal(cfg)
	if _, e := Read(strings.NewReader(string(b))); e != nil {
		t.Fatal(e)
	}
	for _, body := range []string{string(b) + ` {}`, `{"version":1,"profiles":[],"approved":true}`, `{"version":1,"profiles":[{"id":"x","family":"x","polymarket_query":"x","kalshi_series":["../evil"]}]}`} {
		if _, e := Read(strings.NewReader(body)); e == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	o.Top = 11
	if e := o.Validate(); e == nil {
		t.Fatal("unbounded top accepted")
	}
}

func TestFedProfileScreensMeetingBucketsAndExceptions(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	cfg.Profiles[0] = Profile{ID: "fed-decisions", Family: "central_bank_decision", Query: "Fed decision", Series: []string{"KXFEDDECISION"}}
	title := "Will the Fed increase interest rates by 25 bps after the December 2026 meeting?"
	g.page.Markets[0].Question = title
	k.page.Markets[0].Title = title
	m := g.page.Markets[0]
	m.ID = "456"
	m.Question = "Will no one dissent the December Fed decision?"
	g.page.Markets = append(g.page.Markets, m)
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 1 || r.Samples[0].Unsupported != 1 || r.Draft.Pairs[0].Review != nil {
		t.Fatalf("%+v %v", r, e)
	}
	k.page.Markets[0].Title = "Will the Fed decrease interest rates by 25 bps after the December 2026 meeting?"
	r, e = Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 0 || r.Samples[0].Filters.RejectionReasons["fed_action"] != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}

func TestNBADiscoveryRetainsMappedTeamAssetsAndSkipsProps(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	o.Horizon = 7 * 24 * time.Hour
	cfg.Profiles[0] = Profile{ID: "nba-games", Family: "sports_game", Query: "NBA vs", Series: []string{"KXNBAGAME"}}
	p := &g.page.Markets[0]
	p.Question = "Jazz vs. Trail Blazers"
	p.SportsMarketType = "moneyline"
	p.Description = "In the upcoming NBA game between Jazz and Trail Blazers, originally scheduled for Thursday, December 3, 2026 at 10:00 PM ET:\nIf the Jazz win, the market will resolve to \"Jazz\". If the Trail Blazers win, the market will resolve to \"Trail Blazers\"."
	p.Outcomes = []models.Outcome{{Name: "Trail Blazers", TokenID: "22"}, {Name: "Jazz", TokenID: "11"}}
	prop := *p
	prop.ID = "456"
	prop.SportsMarketType = "spreads"
	g.page.Markets = append(g.page.Markets, prop)
	k.page.Markets[0].Ticker = "KXNBAGAME-26DEC03UTAPOR-UTA"
	k.page.Markets[0].EventTicker = "KXNBAGAME-26DEC03UTAPOR"
	k.page.Markets[0].YesSubtitle = "Utah"
	k.page.Markets[0].RulesPrimary = "If Utah wins the Utah vs Portland Pro Basketball game originally scheduled for Dec 3, 2026, then the market resolves to Yes."
	r, e := Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 1 || r.Samples[0].Unsupported != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	pair := r.Queue[0].Pair
	if pair.NBAMapping == nil || pair.NBAMapping.SelectedAsset != "11" || pair.NBAMapping.SelectedTeam != "UTA" || pair.Review != nil || pair.Relation != "same" {
		t.Fatal(pair)
	}
	b, _ := json.Marshal(r.Draft)
	if _, e := shortlist.Read(strings.NewReader(string(b))); e != nil {
		t.Fatal(e)
	}
	tracked.Pairs = []shortlist.Pair{pair}
	r, e = Discover(context.Background(), cfg, tracked, g, k, o)
	if e != nil || len(r.Queue) != 0 || r.Samples[0].Filters.TrackedPairs != 1 {
		t.Fatal(r, e)
	}
}

func TestDiscoverySettlementConflictExcludedUnknownRetained(t *testing.T) {
	cfg, tracked, g, k, o := fixture()
	g.page.Markets[0].Description = "If the event is canceled, this market will resolve to 50-50."
	k.page.Markets[0].RulesPrimary = "If the event is canceled, this market will resolve to a fair price."
	r, err := Discover(context.Background(), cfg, tracked, g, k, o)
	if err != nil || len(r.Queue) != 0 || r.Draft != nil || r.Samples[0].Filters.SettlementConflicts != 1 {
		t.Fatal(r, err)
	}
	k.page.Markets[0].RulesPrimary = "Cancellation rules not provided in this response."
	r, err = Discover(context.Background(), cfg, tracked, g, k, o)
	if err != nil || len(r.Queue) != 1 || r.Queue[0].Comparison.Settlement.Unknown != 4 || r.Queue[0].Comparison.Settlement.PricingEligible || r.Draft.Pairs[0].Review != nil {
		t.Fatal(r, err)
	}
}
