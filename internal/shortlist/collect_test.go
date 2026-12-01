package shortlist

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/registry"
)

func fixture() (Config, Services) {
	cfg := Config{Version: 1, Scope: "Synthetic sample", Pairs: []Pair{{ID: "test", Family: "decision", PolymarketID: "123", KalshiTicker: "TEST-1", Relation: "same"}}}
	s := registry.Snapshot{Polymarket: matching.Contract{ID: "123", RulesPrimary: "No change on cancellation."}, Kalshi: matching.Contract{ID: "TEST-1", RulesPrimary: "No change on cancellation."}, TermsSHA256: strings.Repeat("b", 64)}
	services := Services{Capture: func(context.Context, Pair) (registry.Snapshot, error) { return s, nil }, Clarifications: func(_ context.Context, f, id string, limit, offset int) (polymarket.ClarificationPage, error) {
		return polymarket.ClarificationPage{Filter: f, ID: id, Offset: offset, Records: []json.RawMessage{}}, nil
	}, Document: func(context.Context, string) ([]byte, error) { return []byte("Official reference"), nil }}
	return cfg, services
}
func recordReview(p *Pair, fingerprint, verdict string) {
	p.Review = &Review{EvidenceFingerprint: fingerprint, Checks: []Check{{Dimension: "cancellation", Verdict: verdict, Reason: "Synthetic interpretation for test only", Evidence: []Evidence{{Venue: "polymarket", Field: "rules_primary", Excerpt: "No change on cancellation."}, {Venue: "kalshi", Field: "rules_primary", Excerpt: "No change on cancellation."}}}}}
}
func TestSameWordingDoesNotAutomaticallyAlignOrApprove(t *testing.T) {
	cfg, s := fixture()
	r, e := Collect(context.Background(), cfg, s, 1)
	if e != nil || r.Results[0].Aligned != 0 || r.Results[0].Unresolved != len(dimensions) || r.Results[0].Status != "needs_review" {
		t.Fatalf("%+v %v", r, e)
	}
	review := &Review{EvidenceFingerprint: r.Results[0].Fingerprint}
	for _, d := range dimensions {
		review.Checks = append(review.Checks, Check{Dimension: d, Verdict: "aligned", Reason: "Synthetic", Evidence: []Evidence{{Venue: "polymarket", Field: "rules_primary", Excerpt: "No change"}, {Venue: "kalshi", Field: "rules_primary", Excerpt: "No change"}}})
	}
	cfg.Pairs[0].Review = review
	r, e = Collect(context.Background(), cfg, s, 1)
	if e != nil || r.Results[0].Aligned != len(dimensions) || r.Results[0].Status != "needs_review" {
		t.Fatal("review dimensions approved a pair", r, e)
	}
}
func TestClarificationChangeInvalidatesPriorInterpretation(t *testing.T) {
	cfg, s := fixture()
	r, _ := Collect(context.Background(), cfg, s, 1)
	recordReview(&cfg.Pairs[0], r.Results[0].Fingerprint, "conflict")
	r, _ = Collect(context.Background(), cfg, s, 1)
	if r.Results[0].Status != "recognized_conflict" {
		t.Fatal(r)
	}
	s.Clarifications = func(_ context.Context, f, id string, limit, offset int) (polymarket.ClarificationPage, error) {
		return polymarket.ClarificationPage{Filter: f, ID: id, Records: []json.RawMessage{json.RawMessage(`{"content":"New notice"}`)}}, nil
	}
	r, _ = Collect(context.Background(), cfg, s, 1)
	if r.Results[0].Status != "review_stale" || r.Results[0].Conflicts != 0 {
		t.Fatal("stale finding applied", r)
	}
}
func TestDocumentChangeAndFetchFailureInvalidateReview(t *testing.T) {
	cfg, s := fixture()
	cfg.Documents = []DocumentSpec{{ID: "ref", URL: "https://docs.polymarket.com/concepts/resolution.md", Note: "Pinned reference"}}
	r, _ := Collect(context.Background(), cfg, s, 1)
	recordReview(&cfg.Pairs[0], r.Results[0].Fingerprint, "aligned")
	s.Document = func(context.Context, string) ([]byte, error) { return []byte("Changed rules"), nil }
	r, _ = Collect(context.Background(), cfg, s, 1)
	if r.Results[0].Status != "review_stale" || r.Results[0].Aligned != 0 {
		t.Fatal("changed document not bound", r)
	}
	s.Document = func(context.Context, string) ([]byte, error) { return nil, fmt.Errorf("HTTP 429") }
	r, _ = Collect(context.Background(), cfg, s, 1)
	if r.Results[0].Status != "collection_incomplete" || len(r.Results[0].Errors) == 0 || r.Results[0].Aligned != 0 {
		t.Fatal("fetch failure hidden", r)
	}
}
func TestCappedOrRepeatedClarificationsAreIncomplete(t *testing.T) {
	for _, pages := range []int{1, 2} {
		cfg, s := fixture()
		s.Clarifications = func(_ context.Context, f, id string, limit, offset int) (polymarket.ClarificationPage, error) {
			return polymarket.ClarificationPage{Filter: f, ID: id, Offset: offset, Records: []json.RawMessage{json.RawMessage(`{"id":1}`)}, HasMore: true}, nil
		}
		r, e := Collect(context.Background(), cfg, s, pages)
		if e != nil || r.Results[0].Status != "collection_incomplete" {
			t.Fatalf("%+v %v", r, e)
		}
	}
}
func TestFailedCaptureWithholdsFindingsAndKeepsOtherRows(t *testing.T) {
	cfg, s := fixture()
	cfg.Pairs = append(cfg.Pairs, Pair{ID: "failed", Family: "decision", PolymarketID: "999", KalshiTicker: "TEST-2", Relation: "same"})
	capture := s.Capture
	s.Capture = func(ctx context.Context, p Pair) (registry.Snapshot, error) {
		if p.ID == "failed" {
			return registry.Snapshot{}, fmt.Errorf("unavailable")
		}
		return capture(ctx, p)
	}
	r, _ := Collect(context.Background(), cfg, s, 1)
	if len(r.Results) != 2 || r.Results[0].Pair.ID != "test" || r.Results[1].Status != "collection_incomplete" {
		t.Fatal(r)
	}
}
func TestInvalidExcerptCannotSupplyAnAlignedDimension(t *testing.T) {
	cfg, s := fixture()
	r, _ := Collect(context.Background(), cfg, s, 1)
	recordReview(&cfg.Pairs[0], r.Results[0].Fingerprint, "aligned")
	cfg.Pairs[0].Review.Checks[0].Evidence[0].Excerpt = "Absent text"
	r, _ = Collect(context.Background(), cfg, s, 1)
	if r.Results[0].Aligned != 0 {
		t.Fatal("bad excerpt accepted")
	}
}
func TestNominationChecklistIncludesDeathCases(t *testing.T) {
	if len(Dimensions("presidential_nomination")) != 10 {
		t.Fatal("death contingencies missing")
	}
}

func TestMissingPrimaryRulesAreIncomplete(t *testing.T) {
	cfg, services := fixture()
	original := services.Capture
	services.Capture = func(ctx context.Context, p Pair) (registry.Snapshot, error) {
		s, e := original(ctx, p)
		s.Polymarket.RulesPrimary = ""
		return s, e
	}
	r, e := Collect(context.Background(), cfg, services, 1)
	if e != nil || r.Results[0].Status != "collection_incomplete" || len(r.Results[0].Errors) == 0 {
		t.Fatalf("report=%+v err=%v", r, e)
	}
}
