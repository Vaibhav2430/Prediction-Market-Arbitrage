// Package discovery builds a bounded new-review queue from public catalogs.
// Passing its pattern filters never verifies contract equivalence.
package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/shortlist"
)

type Profile struct {
	ID     string   `json:"id"`
	Family string   `json:"family"`
	Query  string   `json:"polymarket_query"`
	Series []string `json:"kalshi_series"`
}
type Config struct {
	Version  int       `json:"version"`
	Profiles []Profile `json:"profiles"`
}

func Read(r io.Reader) (Config, error) {
	var cfg Config
	b, e := io.ReadAll(io.LimitReader(r, (1<<20)+1))
	if e != nil {
		return cfg, e
	}
	if len(b) > 1<<20 {
		return cfg, fmt.Errorf("discovery config exceeds 1 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if e := dec.Decode(&cfg); e != nil {
		return cfg, e
	}
	if e := dec.Decode(new(any)); e != io.EOF {
		return cfg, fmt.Errorf("expected exactly one discovery config")
	}
	if cfg.Version != 1 || len(cfg.Profiles) < 1 || len(cfg.Profiles) > 10 {
		return cfg, fmt.Errorf("requires version 1 and 1..10 discovery profiles")
	}
	seen := map[string]bool{}
	ticker := regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,99}$`)
	for _, p := range cfg.Profiles {
		if strings.TrimSpace(p.ID) == "" || seen[p.ID] || strings.TrimSpace(p.Family) == "" || strings.TrimSpace(p.Query) == "" || len(p.Query) > 256 || len(p.Series) < 1 || len(p.Series) > 3 {
			return cfg, fmt.Errorf("invalid/duplicate profile %q", p.ID)
		}
		seen[p.ID] = true
		series := map[string]bool{}
		for _, s := range p.Series {
			if !ticker.MatchString(s) || series[s] {
				return cfg, fmt.Errorf("invalid/duplicate series in %s", p.ID)
			}
			series[s] = true
		}
	}
	return cfg, nil
}

type Gamma interface {
	SearchActiveMarkets(context.Context, string, int, int) (polymarket.SearchPage, error)
}
type Kalshi interface {
	FetchOpenMarkets(context.Context, int, string, string) (kalshi.MarketPage, error)
}
type Options struct {
	ExactRules                               bool
	Pages, PageSize, Events, MaxMarkets, Top int
	Threshold                                float64
	Now                                      time.Time
	Horizon                                  time.Duration
}

func (o Options) Validate() error {
	if o.Pages < 1 || o.Pages > 3 || o.PageSize < 1 || o.PageSize > 100 || o.Events < 1 || o.Events > 10 || o.MaxMarkets < 1 || o.MaxMarkets > 500 || o.Top < 1 || o.Top > 10 || o.Now.IsZero() || o.Horizon <= 0 || o.Horizon > 90*24*time.Hour || math.IsNaN(o.Threshold) || math.IsInf(o.Threshold, 0) || o.Threshold <= 0 || o.Threshold > 1 {
		return fmt.Errorf("invalid discovery bounds")
	}
	return nil
}

type Sample struct {
	Profile            Profile              `json:"profile"`
	PolymarketMarkets  int                  `json:"polymarket_markets"`
	KalshiMarkets      int                  `json:"kalshi_markets"`
	PolymarketPages    int                  `json:"polymarket_pages"`
	KalshiPages        int                  `json:"kalshi_pages"`
	Unsupported        int                  `json:"unsupported_family_omitted"`
	NonYesNo           int                  `json:"non_yes_no_omitted"`
	OutsideWindow      int                  `json:"outside_or_missing_reported_deadline"`
	NextSearchPage     int                  `json:"next_search_page"`
	SearchHasMore      bool                 `json:"search_has_more"`
	SeriesCursors      map[string]string    `json:"kalshi_series_cursors"`
	Capped             bool                 `json:"market_cap_reached"`
	Filters            matching.FilterStats `json:"filters"`
	SurvivingPairs     int                  `json:"surviving_pairs"`
	RetainedCandidates int                  `json:"retained_candidates"`
	Warnings           []string             `json:"warnings"`
	Errors             []string             `json:"errors"`
}
type Candidate struct {
	ProfileID      string             `json:"profile_id"`
	Family         string             `json:"family"`
	Pair           shortlist.Pair     `json:"draft_pair"`
	UnknownDetails int                `json:"unparsed_detail_count"`
	Comparison     matching.Candidate `json:"comparison"`
}
type Report struct {
	ExactRules  bool              `json:"exact_rule_matching"`
	Mode        string            `json:"mode"`
	GeneratedAt time.Time         `json:"generated_at"`
	WindowStart time.Time         `json:"reported_deadline_from"`
	WindowEnd   time.Time         `json:"reported_deadline_to"`
	Note        string            `json:"note"`
	Samples     []Sample          `json:"samples"`
	Queue       []Candidate       `json:"new_review_queue"`
	Draft       *shortlist.Config `json:"draft_shortlist,omitempty"`
	Evidence    *shortlist.Report `json:"collected_evidence,omitempty"`
	Incomplete  bool              `json:"incomplete"`
}

func inWindow(c matching.Contract, o Options) bool {
	t, e := time.Parse(time.RFC3339Nano, c.Deadline)
	return e == nil && !t.Before(o.Now) && !t.After(o.Now.Add(o.Horizon))
}
func Discover(ctx context.Context, cfg Config, tracked shortlist.Config, gamma Gamma, kal Kalshi, o Options) (Report, error) {
	r := Report{Mode: "read_only_bounded_discovery", GeneratedAt: o.Now.UTC(), WindowStart: o.Now.UTC(), WindowEnd: o.Now.Add(o.Horizon).UTC(), Note: "Pattern-based same-direction screening (NBA uses explicit team-outcome mapping), not equivalence or a full-catalog search. Date window filters platform-reported deadlines, not proven event cutoffs. Narrow API settlement clauses are screened before ranking: known conflicts are excluded; documented matches get review priority. Full settlement review is always required before pricing. Unknown facts remain unresolved; inverted equivalents and lower-ranked/unsampled markets may be missed. No pricing, approval, registry changes or trading.", Samples: []Sample{}, Queue: []Candidate{}}
	if e := o.Validate(); e != nil {
		return r, e
	}
	r.ExactRules = o.ExactRules
	if o.ExactRules {
		r.Mode = "read_only_bounded_rule_discovery"
		r.Note = "Exact documented rule-field screening, independent of text similarity. Unknown ordinary facts remain unresolved and cannot enter the candidate queue. Known boundary/policy conflicts are excluded. Matching ordinary fields with unresolved settlement rules remain manual research only. Narrow API patterns do not interpret all linked terms or notice scopes. Same-YES direction only, no semantic proof, full-catalog coverage, pricing, approval or trading."
	}
	already := map[string]bool{}
	for _, p := range tracked.Pairs {
		already[matching.PairKey(p.PolymarketID, p.KalshiTicker)] = true
	}
	queue := map[string]Candidate{}
	for _, profile := range cfg.Profiles {
		sample := Sample{Profile: profile, SeriesCursors: map[string]string{}, Warnings: []string{}, Errors: []string{}}
		ps, ks := []matching.Contract{}, []matching.Contract{}
		provenance := map[string]models.Market{}
		seenP, seenK := map[string]bool{}, map[string]bool{}
		for page := 1; page <= o.Pages; page++ {
			if e := ctx.Err(); e != nil {
				sample.Errors = append(sample.Errors, e.Error())
				break
			}
			eventLimit := o.Events
			if profile.Family == "sports_game" && eventLimit > 2 {
				eventLimit = 2
			}
			data, e := gamma.SearchActiveMarkets(ctx, profile.Query, eventLimit, page)
			if e != nil {
				sample.Errors = append(sample.Errors, "Polymarket: "+e.Error())
				break
			}
			sample.PolymarketPages++
			sample.NextSearchPage = page + 1
			sample.SearchHasMore = data.HasMore
			for _, w := range data.Warnings {
				sample.Warnings = append(sample.Warnings, "Polymarket: "+w.Error())
			}
			for _, m := range data.Markets {
				if seenP[m.ID] {
					continue
				}
				seenP[m.ID] = true
				c, ok := matching.FromPolymarket(m)
				if profile.Family == "sports_game" {
					c, ok = matching.FromNBAPolymarket(m)
					if !ok {
						sample.Unsupported++
						continue
					}
				}
				if !ok {
					sample.NonYesNo++
					continue
				}
				if profile.Family == "retail_sales_release" && !retailSalesSupported(c) {
					sample.Unsupported++
					continue
				}
				if profile.ID == "fed-decisions" && matching.Extract(c).Fed == nil {
					sample.Unsupported++
					continue
				}
				if !inWindow(c, o) || (profile.Family == "sports_game" && !matching.NBAScheduledDateWithin(c, o.Now, o.Horizon)) {
					sample.OutsideWindow++
					continue
				}
				if len(ps) >= o.MaxMarkets {
					sample.Capped = true
					break
				}
				ps = append(ps, c)
				provenance[m.ID] = m
			}
			if !data.HasMore || sample.Capped {
				break
			}
		}
		for _, series := range profile.Series {
			cursor := ""
			seenCursor := map[string]bool{}
			for page := 0; page < o.Pages; page++ {
				if e := ctx.Err(); e != nil {
					sample.Errors = append(sample.Errors, e.Error())
					break
				}
				data, e := kal.FetchOpenMarkets(ctx, o.PageSize, cursor, series)
				if e != nil {
					sample.Errors = append(sample.Errors, "Kalshi "+series+": "+e.Error())
					break
				}
				sample.KalshiPages++
				for _, w := range data.Warnings {
					sample.Warnings = append(sample.Warnings, "Kalshi: "+w.Error())
				}
				for _, m := range data.Markets {
					if seenK[m.Ticker] {
						continue
					}
					seenK[m.Ticker] = true
					c := matching.FromKalshi(m)
					if profile.Family == "sports_game" {
						var ok bool
						c, ok = matching.FromNBAKalshi(m)
						if !ok {
							sample.Unsupported++
							continue
						}
					}
					if profile.Family == "retail_sales_release" && !retailSalesSupported(c) {
						sample.Unsupported++
						continue
					}
					if profile.ID == "fed-decisions" && matching.Extract(c).Fed == nil {
						sample.Unsupported++
						continue
					}
					if !inWindow(c, o) || (profile.Family == "sports_game" && !matching.NBAScheduledDateWithin(c, o.Now, o.Horizon)) {
						sample.OutsideWindow++
						continue
					}
					if len(ks) >= o.MaxMarkets {
						sample.Capped = true
						break
					}
					ks = append(ks, c)
				}
				cursor = data.Cursor
				sample.SeriesCursors[series] = cursor
				if cursor == "" {
					break
				}
				if seenCursor[cursor] {
					sample.Errors = append(sample.Errors, "Kalshi "+series+" cursor repeated")
					break
				}
				seenCursor[cursor] = true
				if len(ks) >= o.MaxMarkets {
					sample.Capped = true
					break
				}
			}
			if len(ks) >= o.MaxMarkets {
				break
			}
		}
		sample.PolymarketMarkets = len(ps)
		sample.KalshiMarkets = len(ks)
		candidates, total, stats, e := matching.FindDetailed(ctx, ps, ks, matching.Options{ExactRules: o.ExactRules, Threshold: o.Threshold, Top: 50, TrackedPairs: already, RulesFirst: true, SettlementFirst: true})
		sample.Filters = stats
		sample.SurvivingPairs = total
		sample.RetainedCandidates = len(candidates)
		if e != nil {
			sample.Errors = append(sample.Errors, "matching: "+e.Error())
		}
		if total > len(candidates) {
			sample.Warnings = append(sample.Warnings, "Retained only the top 50 rule/settlement-prioritized survivors in this profile; lower-ranked candidates may be omitted. Documented policy matches rank ahead of text similarity; unknowns remain unresolved.")
		}
		if sample.Capped {
			sample.Warnings = append(sample.Warnings, "Market cap reached; continuation can omit the remainder of the capped page. Narrow or expand the profile deliberately.")
		}
		if sample.SearchHasMore || anyCursor(sample.SeriesCursors) {
			sample.Warnings = append(sample.Warnings, "Page bounds reached with more results possible; continuation is reported, not fetched automatically.")
		}
		if len(sample.Errors) > 0 || len(sample.Warnings) > 0 {
			r.Incomplete = true
		}
		for _, c := range candidates {
			m := provenance[c.Polymarket.ID]
			pair := shortlist.Pair{ID: "discovered-" + m.ID + "-" + strings.ToLower(c.Kalshi.ID), Family: profile.Family, PolymarketID: m.ID, KalshiTicker: c.Kalshi.ID, Relation: "same", EventIDs: unique(m.EventIDs), QuestionID: m.QuestionID}
			if c.Polymarket.NBA != nil {
				pair.NBAMapping = c.Polymarket.NBA.Mapping
			}
			if len(pair.EventIDs) > 5 {
				pair.EventIDs = pair.EventIDs[:5]
				c.Warnings = append(c.Warnings, "Event IDs limited to five for draft collection.")
			}
			entry := Candidate{ProfileID: profile.ID, Family: profile.Family, Pair: pair, UnknownDetails: len(c.PolymarketFacts.Unknown) + len(c.KalshiFacts.Unknown), Comparison: c}
			if c.Rules != nil {
				entry.UnknownDetails = c.Rules.Unknown
			}
			key := matching.PairKey(m.ID, c.Kalshi.ID)
			previous, exists := queue[key]
			if !exists || better(entry, previous) {
				queue[key] = entry
			}
		}
		r.Samples = append(r.Samples, sample)
	}
	for _, c := range queue {
		r.Queue = append(r.Queue, c)
	}
	sort.Slice(r.Queue, func(i, j int) bool { return better(r.Queue[i], r.Queue[j]) })
	if len(r.Queue) > o.Top {
		r.Queue = r.Queue[:o.Top]
	}
	if len(r.Queue) > 0 {
		draft := shortlist.Config{Version: 1, Scope: "Automatically discovered bounded same-direction candidates (NBA team labels explicitly mapped to Kalshi YES); all require manual review. Not the approval registry.", Documents: tracked.Documents, Pairs: []shortlist.Pair{}}
		for _, c := range r.Queue {
			draft.Pairs = append(draft.Pairs, c.Pair)
		}
		// Validate generated manifests before presenting them for later collection.
		b, _ := json.Marshal(draft)
		if _, e := shortlist.Read(bytes.NewReader(b)); e != nil {
			return r, fmt.Errorf("invalid generated shortlist: %w", e)
		}
		r.Draft = &draft
	}
	return r, nil
}
func anyCursor(cursors map[string]string) bool {
	for _, c := range cursors {
		if c != "" {
			return true
		}
	}
	return false
}
func unique(ids []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
func better(a, b Candidate) bool {
	if a.Comparison.Rules != nil && b.Comparison.Rules != nil {
		x, y := a.Comparison.Rules, b.Comparison.Rules
		if x.Matches != y.Matches {
			return x.Matches > y.Matches
		}
		if x.Unknown != y.Unknown {
			return x.Unknown < y.Unknown
		}
	}
	x, y := a.Comparison.Settlement, b.Comparison.Settlement
	if x != nil && y != nil {
		if x.Matches != y.Matches {
			return x.Matches > y.Matches
		}
		if x.Unknown != y.Unknown {
			return x.Unknown < y.Unknown
		}
	}
	if a.UnknownDetails != b.UnknownDetails {
		return a.UnknownDetails < b.UnknownDetails
	}
	if a.Comparison.Similarity != b.Comparison.Similarity {
		return a.Comparison.Similarity > b.Comparison.Similarity
	}
	return matching.PairKey(a.Pair.PolymarketID, a.Pair.KalshiTicker) < matching.PairKey(b.Pair.PolymarketID, b.Pair.KalshiTicker)
}
