package matching

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

// NBAOutcomeMapping retains real labels/assets; no team outcome is renamed Yes or No.
// The relationship to Kalshi YES is a review hypothesis, including no-result cases.
type NBAOutcomeMapping struct {
	SelectedTeam  string `json:"selected_team"`
	SelectedLabel string `json:"selected_label"`
	SelectedAsset string `json:"selected_asset_id"`
	OpponentTeam  string `json:"opponent_team"`
	OpponentLabel string `json:"opponent_label"`
	OpponentAsset string `json:"opponent_asset_id"`
}
type NBAGame struct {
	Teams         string             `json:"teams"`
	Date          string             `json:"original_scheduled_date"`
	Winner        string             `json:"winner_team"`
	OriginalStart string             `json:"original_start_wording,omitempty"`
	Overtime      string             `json:"overtime,omitempty"`
	NoResult      string             `json:"no_result_policy,omitempty"`
	Mapping       *NBAOutcomeMapping `json:"polymarket_outcome_mapping,omitempty"`
}

var nbaAliases = func() map[string]string {
	m := map[string]string{}
	for _, row := range []string{
		"ATL|Atlanta|Hawks|Atlanta Hawks", "BOS|Boston|Celtics|Boston Celtics", "BKN|Brooklyn|Nets|Brooklyn Nets", "CHA|Charlotte|Hornets|Charlotte Hornets", "CHI|Chicago|Bulls|Chicago Bulls", "CLE|Cleveland|Cavaliers|Cleveland Cavaliers", "DAL|Dallas|Mavericks|Dallas Mavericks", "DEN|Denver|Nuggets|Denver Nuggets", "DET|Detroit|Pistons|Detroit Pistons", "GSW|Golden State|Warriors|Golden State Warriors", "HOU|Houston|Rockets|Houston Rockets", "IND|Indiana|Pacers|Indiana Pacers", "LAC|Los Angeles C|Clippers|Los Angeles Clippers", "LAL|Los Angeles L|Lakers|Los Angeles Lakers", "MEM|Memphis|Grizzlies|Memphis Grizzlies", "MIA|Miami|Heat|Miami Heat", "MIL|Milwaukee|Bucks|Milwaukee Bucks", "MIN|Minnesota|Timberwolves|Minnesota Timberwolves", "NOP|New Orleans|Pelicans|New Orleans Pelicans", "NYK|New York|Knicks|New York Knicks", "OKC|Oklahoma City|Thunder|Oklahoma City Thunder", "ORL|Orlando|Magic|Orlando Magic", "PHI|Philadelphia|76ers|Philadelphia 76ers", "PHX|Phoenix|Suns|Phoenix Suns", "POR|Portland|Trail Blazers|Portland Trail Blazers", "SAC|Sacramento|Kings|Sacramento Kings", "SAS|San Antonio|Spurs|San Antonio Spurs", "TOR|Toronto|Raptors|Toronto Raptors", "UTA|Utah|Jazz|Utah Jazz", "WAS|Washington|Wizards|Washington Wizards",
	} {
		parts := strings.Split(row, "|")
		for _, a := range parts[1:] {
			m[strings.ToLower(a)] = parts[0]
		}
	}
	return m
}()

func nbaTeam(s string) string     { return nbaAliases[strings.ToLower(strings.TrimSpace(s))] }
func nbaTeams(a, b string) string { v := []string{a, b}; sort.Strings(v); return strings.Join(v, "/") }

var nbaQuestion = regexp.MustCompile(`(?i)^(.+?) vs\.? (.+?)$`)

var nbaPayout = regexp.MustCompile(`(?i)If the (.+?) win, the market will resolve to "([^"]+)"\.`)

var polyNBAGame = regexp.MustCompile(`(?i)^In the upcoming NBA game between (.+?) and (.+?), originally scheduled for ([^\n]+):`)
var kalNBAGame = regexp.MustCompile(`(?i)^If (.+?) wins the (.+?) vs (.+?) Pro Basketball game originally scheduled for ([^,]+, [0-9]{4}), then the market resolves to Yes\.$`)

func nbaDate(s string) string {
	o, ok := observationDate(s)
	if !ok || o.Year == 0 {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", o.Year, o.Month, o.Day)
}
func nbaPolicies(c Contract, g *NBAGame) {
	text := strings.ToLower(c.RulesPrimary + " " + c.RulesSecondary)
	if strings.Contains(text, "including any overtime periods") {
		g.Overtime = "included"
	}
	if strings.Contains(text, "excluding overtime") {
		g.Overtime = "excluded"
	}
	if strings.Contains(text, "this market will resolve 50-50") {
		g.NoResult = "split_50_50"
	}
	if strings.Contains(text, "all markets will resolve to a fair price") {
		g.NoResult = "exchange_fair_price"
	}
}

func FromNBAPolymarket(m models.Market) (Contract, bool) {
	// Spreads can carry the same two team labels. Require typed full-game moneyline metadata.
	if m.SportsMarketType != "moneyline" || len(m.Outcomes) != 2 {
		return Contract{}, false
	}
	match := polyNBAGame.FindStringSubmatch(strings.TrimSpace(m.Description))
	if match == nil {
		return Contract{}, false
	}
	a, b := nbaTeam(match[1]), nbaTeam(match[2])
	question := nbaQuestion.FindStringSubmatch(m.Question)
	if question == nil || nbaTeam(question[1]) != a || nbaTeam(question[2]) != b {
		return Contract{}, false
	}
	date := nbaDate(match[3])
	if a == "" || b == "" || a == b || date == "" {
		return Contract{}, false
	}
	first, second := m.Outcomes[0], m.Outcomes[1]
	x, y := nbaTeam(first.Name), nbaTeam(second.Name)
	if x == "" || y == "" || x == y || nbaTeams(a, b) != nbaTeams(x, y) || first.TokenID == "" || second.TokenID == "" || first.TokenID == second.TokenID {
		return Contract{}, false
	}
	clauses := nbaPayout.FindAllStringSubmatch(m.Description, -1)
	if len(clauses) != 2 {
		return Contract{}, false
	}
	mapped := map[string]bool{}
	for _, clause := range clauses {
		team := nbaTeam(clause[1])
		label := strings.TrimSpace(clause[2])
		if team == "" || mapped[team] || nbaTeam(label) != team || (label != first.Name && label != second.Name) {
			return Contract{}, false
		}
		mapped[team] = true
	}
	if !mapped[x] || !mapped[y] {
		return Contract{}, false
	}
	if x > y {
		first, second = second, first
		x, y = y, x
	}
	c := Contract{Venue: "polymarket", ID: m.ID, Title: m.Question, Event: strings.Join(m.EventTitles, "; "), YesLabel: first.Name, NoLabel: second.Name, Deadline: m.EndDate, DeadlineKind: "Gamma endDate", RulesPrimary: m.Description, ResolutionSource: m.ResolutionSource}
	c.NBA = &NBAGame{Teams: nbaTeams(a, b), Date: date, Winner: x, OriginalStart: match[3], Mapping: &NBAOutcomeMapping{SelectedTeam: x, SelectedLabel: first.Name, SelectedAsset: first.TokenID, OpponentTeam: y, OpponentLabel: second.Name, OpponentAsset: second.TokenID}}
	nbaPolicies(c, c.NBA)
	return c, true
}
func FromNBAKalshi(m kalshi.Market) (Contract, bool) {
	if !strings.HasPrefix(m.EventTicker, "KXNBAGAME-") {
		return Contract{}, false
	}
	match := kalNBAGame.FindStringSubmatch(strings.TrimSpace(m.RulesPrimary))
	if match == nil {
		return Contract{}, false
	}
	winner, a, b := nbaTeam(match[1]), nbaTeam(match[2]), nbaTeam(match[3])
	date := nbaDate(match[4])
	if a == "" || b == "" || a == b || date == "" || (winner != a && winner != b) || nbaTeam(m.YesSubtitle) != winner {
		return Contract{}, false
	}
	c := FromKalshi(m)
	c.NBA = &NBAGame{Teams: nbaTeams(a, b), Date: date, Winner: winner, OriginalStart: match[4]}
	nbaPolicies(c, c.NBA)
	return c, true
}

func orientNBA(c Contract, winner string) Contract {
	if c.NBA == nil || c.NBA.Mapping == nil || c.NBA.Winner == winner {
		return c
	}
	g := *c.NBA
	m := *g.Mapping
	if m.OpponentTeam != winner {
		return c
	}
	m.SelectedTeam, m.OpponentTeam = m.OpponentTeam, m.SelectedTeam
	m.SelectedLabel, m.OpponentLabel = m.OpponentLabel, m.SelectedLabel
	m.SelectedAsset, m.OpponentAsset = m.OpponentAsset, m.SelectedAsset
	g.Mapping = &m
	g.Winner = winner
	c.NBA = &g
	c.YesLabel = m.SelectedLabel
	c.NoLabel = m.OpponentLabel
	return c
}
func NBAIdentity(c Contract) string {
	if c.NBA == nil {
		return ""
	}
	return c.NBA.Teams + "/" + c.NBA.Date
}

// AmbiguousNBAGames identifies multiple market/game identities for the same teams/date.
// It withholds those games rather than assuming a doubleheader or duplicate is the same event.
func AmbiguousNBAGames(cs []Contract) map[string]bool {
	groups := map[string]map[string]bool{}
	for _, c := range cs {
		key := NBAIdentity(c)
		if key == "" {
			continue
		}
		id := c.ID
		if c.Venue == "kalshi" {
			id = c.Event
		}
		if groups[key] == nil {
			groups[key] = map[string]bool{}
		}
		groups[key][id] = true
	}
	out := map[string]bool{}
	for key, ids := range groups {
		if len(ids) > 1 {
			out[key] = true
		}
	}
	return out
}

// NBAScheduledDateWithin bounds original game dates separately from trading deadlines.
func NBAScheduledDateWithin(c Contract, now time.Time, horizon time.Duration) bool {
	if c.NBA == nil {
		return false
	}
	d, e := time.Parse("2006-01-02", c.NBA.Date)
	if e != nil {
		return false
	}
	// One day of tolerance accommodates venue-local date versus UTC. It is not identity evidence.
	return !d.Before(now.UTC().Truncate(24*time.Hour).Add(-24*time.Hour)) && !d.After(now.Add(horizon))
}

func ValidNBAMapping(m NBAOutcomeMapping) bool {
	return nbaTeam(m.SelectedLabel) == m.SelectedTeam && nbaTeam(m.OpponentLabel) == m.OpponentTeam && m.SelectedTeam != "" && m.OpponentTeam != "" && m.SelectedTeam != m.OpponentTeam && m.SelectedAsset != "" && m.OpponentAsset != "" && m.SelectedAsset != m.OpponentAsset
}
func OrientNBAPolymarket(c Contract, winner string) Contract { return orientNBA(c, winner) }
