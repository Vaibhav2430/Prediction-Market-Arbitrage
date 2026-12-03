package settlement

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
)

// PayoutPair explicitly states both per-unit outcome payouts. No complement is
// inferred for split, void, unknown or discretionary settlements.
type PayoutPair struct {
	Selected string `json:"selected"`
	Other    string `json:"other"`
}

// NBATerms records a manually reviewed extraction. The PDF digest binds the
// source bytes; Text is reviewed research, not an automatic legal interpretation.
type NBATerms struct {
	URL        string    `json:"url"`
	SHA256     string    `json:"sha256"`
	ReviewedAt time.Time `json:"reviewed_at"`
	Text       string    `json:"reviewed_text"`
}
type NBAResearch struct {
	Terms      *NBATerms         `json:"terms,omitempty"`
	CapturedAt time.Time         `json:"captured_at"`
	Polymarket matching.Contract `json:"polymarket"`
	Kalshi     matching.Contract `json:"kalshi"`
	Model      Model             `json:"model"`
	Notes      []string          `json:"notes"`
}

func NBARulesFingerprint(p, k matching.Contract) string {
	b, _ := json.Marshal(struct {
		Version            int
		Polymarket, Kalshi matching.Contract
	}{1, p, k})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// NBAFingerprint includes reviewed document identity and extraction when present.
// Legacy API-only research retains its original fingerprint.
func NBAFingerprint(p, k matching.Contract, terms *NBATerms) string {
	if terms == nil {
		return NBARulesFingerprint(p, k)
	}
	b, _ := json.Marshal(struct {
		API   string
		Terms *NBATerms
	}{NBARulesFingerprint(p, k), terms})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func (r NBAResearch) Binding() Binding {
	return Binding{PairID: r.Model.PairID, RulesFingerprint: NBAFingerprint(r.Polymarket, r.Kalshi, r.Terms), Relation: "same", Polymarket: r.Polymarket, Kalshi: r.Kalshi, NBATerms: r.Terms}
}

func ReadNBAResearch(r io.Reader) (NBAResearch, error) {
	var result NBAResearch
	b, e := io.ReadAll(io.LimitReader(r, (4<<20)+1))
	if e != nil {
		return result, e
	}
	if len(b) > 4<<20 {
		return result, fmt.Errorf("NBA research exceeds 4 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&result); e != nil {
		return result, e
	}
	if e = dec.Decode(new(any)); e != io.EOF {
		return result, fmt.Errorf("expected one NBA research object")
	}
	if result.Model.Profile != "nba_game" {
		return result, fmt.Errorf("NBA research requires nba_game profile")
	}
	if result.CapturedAt.IsZero() {
		return result, fmt.Errorf("missing NBA capture timestamp")
	}
	_, e = Assess(result.Model, result.Binding())
	return result, e
}

var nbaRequired = []string{"selected_wins", "opponent_wins", "selected_wins_overtime", "opponent_wins_overtime", "postponement", "cancellation", "abandonment", "disputed_outcome"}

func RequiredNBACategories() []string { return append([]string{}, nbaRequired...) }

var payoutDecimal = regexp.MustCompile(`^[01](?:\.[0-9]{1,4})?$`)

func payoutValue(s string) (*big.Rat, error) {
	if !payoutDecimal.MatchString(s) {
		return nil, fmt.Errorf("payout must be a decimal in [0,1] with at most four fractional digits")
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok || n.Sign() < 0 || n.Cmp(big.NewRat(1, 1)) > 0 {
		return nil, fmt.Errorf("payout outside [0,1]")
	}
	return n, nil
}
func assertionPayout(a Assertion) (*big.Rat, *big.Rat, error) {
	if strings.TrimSpace(a.Reason) == "" {
		return nil, nil, fmt.Errorf("NBA assertion needs reasoning")
	}
	if a.Outcome == "unknown" || a.Outcome == "void" {
		if a.Payouts != nil {
			return nil, nil, fmt.Errorf("unknown/void cannot carry numeric payouts")
		}
		return nil, nil, nil
	}
	if a.Outcome != "yes" && a.Outcome != "no" && a.Outcome != "split" {
		return nil, nil, fmt.Errorf("invalid NBA outcome")
	}
	if a.Payouts == nil || len(a.Evidence) == 0 {
		return nil, nil, fmt.Errorf("known NBA payouts need both amounts and evidence")
	}
	p, e := payoutValue(a.Payouts.Selected)
	if e != nil {
		return nil, nil, e
	}
	q, e := payoutValue(a.Payouts.Other)
	if e != nil {
		return nil, nil, e
	}
	want := big.NewRat(1, 1)
	if a.Outcome == "no" {
		want = big.NewRat(0, 1)
	}
	if a.Outcome == "split" {
		want = big.NewRat(1, 2)
	}
	if p.Cmp(want) != 0 || new(big.Rat).Add(p, q).Cmp(big.NewRat(1, 1)) != 0 {
		return nil, nil, fmt.Errorf("NBA outcome and explicit payouts disagree")
	}
	return p, q, nil
}
func assessNBA(m Model, b Binding) (Report, error) {
	r := Report{Profile: m.Profile, Scope: m.Scope, PairID: b.PairID, RulesFingerprint: b.RulesFingerprint, EvidenceSources: m.Sources, Status: "needs_review", Mode: "saved_rules_only", Cases: []CaseResult{}, MissingCategories: []string{}, Notes: []string{
		"NBA research model only: assertions are source-backed interpretations, not proof of game identity, legal meaning or exhaustive scenario coverage. No automatic approval.",
		"Selected/other refer to the explicitly mapped team outcomes. Nominal package payouts are before purchase cost, fees, collateral conversion and execution risk; they are not profit.",
		"Unspecified fair-price and void outcomes remain unresolved. No numeric payout or overall payout floor is inferred from a missing amount.",
	}}
	p, k := b.Polymarket, b.Kalshi
	if m.Version != 2 || m.Relation != "same" || b.Relation != "same" || m.PairID == "" || m.PairID != b.PairID || m.RulesFingerprint != b.RulesFingerprint || b.RulesFingerprint != NBAFingerprint(p, k, b.NBATerms) || strings.TrimSpace(m.Scope) == "" {
		return r, fmt.Errorf("invalid NBA model identity, version, mapping or rule binding")
	}
	if p.NBA == nil || k.NBA == nil || p.NBA.Mapping == nil || !matching.ValidNBAMapping(*p.NBA.Mapping) || matching.NBAIdentity(p) != matching.NBAIdentity(k) || p.NBA.Winner != k.NBA.Winner || p.NBA.Mapping.SelectedTeam != k.NBA.Winner {
		return r, fmt.Errorf("NBA team/game mapping missing or inconsistent")
	}
	r.NBAMapping = p.NBA.Mapping
	if len(m.Cases) < 1 || len(m.Cases) > 100 || len(m.Sources) > 100 {
		return r, fmt.Errorf("NBA model requires 1..100 cases and at most 100 sources")
	}
	if t := b.NBATerms; t != nil {
		u, err := url.Parse(t.URL)
		digest, hashErr := hex.DecodeString(t.SHA256)
		if err != nil || u.Scheme != "https" || u.Host != "assets.kalshi.com" || u.User != nil || !strings.HasPrefix(u.Path, "/contract_terms/") || u.RawQuery != "" || u.Fragment != "" || hashErr != nil || len(digest) != sha256.Size || t.ReviewedAt.IsZero() || strings.TrimSpace(t.Text) == "" {
			return r, fmt.Errorf("invalid reviewed NBA terms identity, digest or extraction")
		}
		r.Notes = append(r.Notes, "Linked Kalshi PDF reviewed manually; document/extraction bound to this model. Public market-page Additional Details was not located; completeness of additional instructions remains unverified.")
	}
	sources := map[string]Evidence{}
	for _, s := range m.Sources {
		c := p
		if s.Venue == "kalshi" {
			c = k
		}
		text := field(c, s.Field)
		if s.Field == "nba_terms" {
			if b.NBATerms == nil || s.Venue != "kalshi" || s.URL != b.NBATerms.URL || s.DocumentSHA256 != b.NBATerms.SHA256 {
				return r, fmt.Errorf("NBA terms evidence is not bound to reviewed document")
			}
			text = b.NBATerms.Text
		}
		if s.ID == "" || sources[s.ID].ID != "" || (s.Venue != "polymarket" && s.Venue != "kalshi") || strings.TrimSpace(s.Excerpt) == "" || strings.TrimSpace(s.Explanation) == "" || !strings.Contains(normalized(text), normalized(s.Excerpt)) {
			return r, fmt.Errorf("NBA evidence missing, duplicated or absent from bound rule field or reviewed terms")
		}
		sources[s.ID] = s
	}
	covered, ids := map[string]bool{}, map[string]bool{}
	minA, minB := big.NewRat(2, 1), big.NewRat(2, 1)
	for _, c := range m.Cases {
		valid := false
		for _, name := range nbaRequired {
			if c.Category == name {
				valid = true
			}
		}
		if !valid || strings.TrimSpace(c.ID) == "" || ids[c.ID] || strings.TrimSpace(c.Description) == "" {
			return r, fmt.Errorf("NBA scenario requires supported category, unique ID and description")
		}
		ids[c.ID] = true
		covered[c.Category] = true
		for _, side := range []struct {
			venue string
			a     Assertion
		}{{"polymarket", c.Polymarket}, {"kalshi", c.Kalshi}} {
			for _, id := range side.a.Evidence {
				if sources[id].Venue != side.venue {
					return r, fmt.Errorf("NBA assertion references missing/wrong-venue evidence")
				}
			}
		}
		py, pn, e := assertionPayout(c.Polymarket)
		if e != nil {
			return r, e
		}
		ky, kn, e := assertionPayout(c.Kalshi)
		if e != nil {
			return r, e
		}
		cr := CaseResult{ID: c.ID, Category: c.Category, Description: c.Description, PolymarketOutcome: c.Polymarket.Outcome, KalshiOutcome: c.Kalshi.Outcome, PolymarketPayouts: c.Polymarket.Payouts, KalshiPayouts: c.Kalshi.Payouts, PolymarketEvidence: c.Polymarket.Evidence, KalshiEvidence: c.Kalshi.Evidence, FirstPackage: "Polymarket " + p.NBA.Mapping.SelectedLabel + " + Kalshi NO", SecondPackage: "Polymarket " + p.NBA.Mapping.OpponentLabel + " + Kalshi YES", Reasons: []string{c.Polymarket.Reason, c.Kalshi.Reason}}
		if py == nil || ky == nil {
			cr.Status = "unresolved"
			r.Unresolved++
			if py != nil && py.Cmp(big.NewRat(1, 2)) == 0 && pn.Cmp(big.NewRat(1, 2)) == 0 && ky == nil {
				cr.Reasons = append(cr.Reasons, "Each package is $0.50 plus its Kalshi leg payout. A package pays below $1 if that leg pays below $0.50; the actual Kalshi payouts remain unresolved.")
			}
		} else {
			a, z := new(big.Rat).Add(py, kn), new(big.Rat).Add(pn, ky)
			cr.FirstPayout = a.FloatString(4)
			cr.SecondPayout = z.FloatString(4)
			if a.Cmp(minA) < 0 {
				minA.Set(a)
			}
			if z.Cmp(minB) < 0 {
				minB.Set(z)
			}
			if a.Cmp(big.NewRat(1, 1)) == 0 && z.Cmp(big.NewRat(1, 1)) == 0 {
				cr.Status = "aligned_in_model"
				r.Aligned++
			} else {
				cr.Status = "incompatible_in_model"
				r.Conflicts++
			}
		}
		r.Cases = append(r.Cases, cr)
	}
	for _, cat := range nbaRequired {
		if !covered[cat] {
			r.MissingCategories = append(r.MissingCategories, cat)
		}
	}
	if r.Conflicts > 0 {
		r.Status = "incompatible_in_model"
	}
	if r.Unresolved == 0 && len(r.MissingCategories) == 0 {
		r.PayoutFloorKnown = true
		r.FirstMinimum = minA.FloatString(4)
		r.SecondMinimum = minB.FloatString(4)
	}
	// Even a fully specified NBA research table cannot unlock registry approval.
	return r, nil
}
