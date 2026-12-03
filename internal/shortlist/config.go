// Package shortlist assembles read-only evidence for a bounded, explicitly
// selected set of pairs. Ranking measures review progress, never equivalence.
package shortlist

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
)

const maxBytes = 4 << 20

var numeric = regexp.MustCompile(`^[0-9]{1,30}$`)
var ticker = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,199}$`)
var dimensions = []string{"event_definition", "outcome_mapping", "resolution_source", "event_cutoff", "cancellation", "postponement", "revisions", "disputed_outcome"}

func Dimensions(family string) []string {
	result := append([]string{}, dimensions...)
	if family == "presidential_nomination" {
		result = append(result, "death_before_acceptance", "death_after_acceptance")
	}
	if family == "sports_game" {
		result = append(result, "game_identity", "overtime", "abandonment", "no_result_payout")
	}
	if family == "daily_temperature" {
		result = append(result, "observation_station", "temperature_measurement", "rounding", "missing_data")
	}
	return result
}

type DocumentSpec struct {
	ID   string `json:"id"`
	URL  string `json:"url"`
	Note string `json:"note"`
}
type Evidence struct {
	Venue          string `json:"venue"`
	Field          string `json:"field"`
	Excerpt        string `json:"excerpt"`
	DocumentSHA256 string `json:"document_sha256,omitempty"`
}
type Check struct {
	Dimension string     `json:"dimension"`
	Verdict   string     `json:"verdict"`
	Reason    string     `json:"reason"`
	Evidence  []Evidence `json:"evidence"`
}
type Review struct {
	EvidenceFingerprint string  `json:"evidence_fingerprint"`
	Checks              []Check `json:"checks"`
}
type Pair struct {
	NBAMapping   *matching.NBAOutcomeMapping `json:"nba_outcome_mapping,omitempty"`
	ID           string                      `json:"id"`
	Family       string                      `json:"family"`
	PolymarketID string                      `json:"polymarket_id"`
	KalshiTicker string                      `json:"kalshi_ticker"`
	Relation     string                      `json:"assumed_yes_relation"`
	EventIDs     []string                    `json:"polymarket_event_ids,omitempty"`
	QuestionID   string                      `json:"polymarket_question_id,omitempty"`
	Review       *Review                     `json:"manual_review,omitempty"`
}
type Config struct {
	Version   int            `json:"version"`
	Scope     string         `json:"scope"`
	Documents []DocumentSpec `json:"reference_documents"`
	Pairs     []Pair         `json:"pairs"`
}

func Read(r io.Reader) (Config, error) {
	var c Config
	b, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return c, err
	}
	if len(b) > maxBytes {
		return c, fmt.Errorf("shortlist config exceeds 4 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return c, fmt.Errorf("expected one config object")
	}
	if c.Version != 1 || strings.TrimSpace(c.Scope) == "" || len(c.Pairs) < 1 || len(c.Pairs) > 20 || len(c.Documents) > 8 {
		return c, fmt.Errorf("requires version 1, scope, 1..20 pairs and at most 8 reference documents")
	}
	seen := map[string]bool{}
	for _, d := range c.Documents {
		if d.ID == "" || seen[d.ID] || !AllowedDocument(d.URL) || strings.TrimSpace(d.Note) == "" {
			return c, fmt.Errorf("invalid/duplicate official reference document")
		}
		seen[d.ID] = true
	}
	seen = map[string]bool{}
	for _, p := range c.Pairs {
		if p.ID == "" || seen[p.ID] || p.Family == "" || !numeric.MatchString(p.PolymarketID) || !ticker.MatchString(p.KalshiTicker) || (p.Relation != "same" && p.Relation != "inverted") || len(p.EventIDs) > 5 {
			return c, fmt.Errorf("invalid/duplicate pair %q", p.ID)
		}
		seen[p.ID] = true
		if p.Family == "sports_game" && (p.Relation != "same" || p.NBAMapping == nil || !matching.ValidNBAMapping(*p.NBAMapping)) {
			return c, fmt.Errorf("sports pair requires explicit NBA team labels and distinct assets")
		}
		if p.Family != "sports_game" && p.NBAMapping != nil {
			return c, fmt.Errorf("NBA mapping requires sports_game family")
		}
		events := map[string]bool{}
		for _, id := range p.EventIDs {
			if !numeric.MatchString(id) || events[id] {
				return c, fmt.Errorf("invalid/duplicate event ID")
			}
			events[id] = true
		}
		if p.QuestionID != "" {
			q := strings.TrimPrefix(p.QuestionID, "0x")
			h, e := hex.DecodeString(q)
			if !strings.HasPrefix(p.QuestionID, "0x") || e != nil || len(h) != 32 {
				return c, fmt.Errorf("invalid question ID")
			}
		}
		if p.Review != nil {
			h, e := hex.DecodeString(p.Review.EvidenceFingerprint)
			if e != nil || len(h) != 32 {
				return c, fmt.Errorf("manual review requires evidence fingerprint")
			}
			checks := map[string]bool{}
			for _, x := range p.Review.Checks {
				valid := false
				for _, name := range Dimensions(p.Family) {
					if x.Dimension == name {
						valid = true
					}
				}
				if !valid || checks[x.Dimension] || strings.TrimSpace(x.Reason) == "" || (x.Verdict != "aligned" && x.Verdict != "conflict" && x.Verdict != "unresolved") {
					return c, fmt.Errorf("invalid/duplicate review dimension")
				}
				checks[x.Dimension] = true
				venues := map[string]bool{}
				for _, e := range x.Evidence {
					if (e.Venue != "polymarket" && e.Venue != "kalshi") || strings.TrimSpace(e.Excerpt) == "" {
						return c, fmt.Errorf("invalid review evidence")
					}
					venues[e.Venue] = true
				}
				if x.Verdict != "unresolved" && (!venues["polymarket"] || !venues["kalshi"]) {
					return c, fmt.Errorf("known verdict requires evidence from both venues")
				}
			}
		}
	}
	return c, nil
}

// General rules are explicit reference selections. Fetching a versioned URL
// does not establish that it is the latest published version.
func AllowedDocument(address string) bool {
	u, e := url.Parse(address)
	if e != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" {
		return false
	}
	switch u.Host {
	case "docs.polymarket.com":
		return strings.HasPrefix(u.Path, "/concepts/")
	case "help.polymarket.com", "help.kalshi.com":
		return strings.HasPrefix(u.Path, "/en/articles/")
	case "kalshi-public-docs.s3.amazonaws.com":
		return strings.HasPrefix(u.Path, "/regulatory/rulebook/") && strings.HasSuffix(u.Path, ".pdf")
	}
	return false
}
