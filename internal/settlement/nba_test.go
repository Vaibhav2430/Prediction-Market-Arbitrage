package settlement

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func nbaResearchFixture(t *testing.T) NBAResearch {
	t.Helper()
	f, e := os.Open("../../data/nba-settlement-model.json")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	r, e := ReadNBAResearch(f)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func nbaBinding(r NBAResearch) Binding {
	return r.Binding()
}
func TestNBAUnknownFairPriceWithholdsPackageAndFloor(t *testing.T) {
	x := nbaResearchFixture(t)
	r, e := Assess(x.Model, nbaBinding(x))
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "needs_review" || r.Aligned != 5 || r.Unresolved != 5 || r.PayoutFloorKnown || r.FirstMinimum != "" || len(r.MissingCategories) != 0 {
		t.Fatalf("%+v", r)
	}
	for _, c := range r.Cases {
		if c.ID == "cancelled-no-result" {
			if c.PolymarketPayouts == nil || c.PolymarketPayouts.Selected != "0.5000" || c.KalshiPayouts != nil || c.FirstPayout != "" || c.SecondPayout != "" || !strings.Contains(strings.Join(c.Reasons, " "), "below $0.50") {
				t.Fatalf("%+v", c)
			}
		}
		if c.ID == "jazz-win" && (c.FirstPayout != "1.0000" || c.SecondPayout != "1.0000") {
			t.Fatal(c)
		}
	}
}
func TestNBAExplicitMismatchAndFractionalArithmetic(t *testing.T) {
	x := nbaResearchFixture(t)
	// A hypothetical binary mismatch produces $0/$2, not an assumed $1 hedge.
	x.Model.Cases = x.Model.Cases[:1]
	x.Model.Cases[0].Kalshi = Assertion{Outcome: "no", Payouts: &PayoutPair{Selected: "0", Other: "1"}, Evidence: []string{"k-win"}, Reason: "Synthetic arithmetic test, not a live rule interpretation."}
	r, e := Assess(x.Model, nbaBinding(x))
	if e != nil || r.Conflicts != 1 || r.Cases[0].FirstPayout != "2.0000" || r.Cases[0].SecondPayout != "0.0000" || r.Status != "incompatible_in_model" {
		t.Fatal(r, e)
	}
	x.Model.Cases[0].Polymarket = Assertion{Outcome: "split", Payouts: &PayoutPair{Selected: "0.5", Other: "0.5"}, Evidence: []string{"p-no-result"}, Reason: "Synthetic split scenario."}
	r, e = Assess(x.Model, nbaBinding(x))
	if e != nil || r.Cases[0].FirstPayout != "1.5000" || r.Cases[0].SecondPayout != "0.5000" || r.PayoutFloorKnown {
		t.Fatal(r, e)
	}
}
func TestNBARejectsFabricatedPayoutsEvidenceAndStaleRules(t *testing.T) {
	for _, tc := range []string{"unknown_amount", "out_of_range", "missing_other", "wrong_venue", "stale", "changed_asset", "unsupported_version"} {
		t.Run(tc, func(t *testing.T) {
			x := nbaResearchFixture(t)
			b := nbaBinding(x)
			switch tc {
			case "unknown_amount":
				x.Model.Cases[5].Kalshi.Payouts = &PayoutPair{Selected: "0.5", Other: "0.5"}
			case "out_of_range":
				x.Model.Cases[0].Polymarket.Payouts.Selected = "1.01"
			case "missing_other":
				x.Model.Cases[0].Polymarket.Payouts.Other = ""
			case "wrong_venue":
				x.Model.Cases[0].Kalshi.Evidence = []string{"p-win"}
			case "stale":
				b.Kalshi.RulesSecondary += " changed rule"
			case "changed_asset":
				m := *b.Polymarket.NBA.Mapping
				g := *b.Polymarket.NBA
				m.SelectedAsset = "999"
				g.Mapping = &m
				b.Polymarket.NBA = &g
			case "unsupported_version":
				x.Model.Version = 1
			}
			if _, e := Assess(x.Model, b); e == nil {
				t.Fatal("invalid NBA model accepted")
			}
		})
	}
}
func TestNBAResearchReaderIsBoundedStrictAndResearchOnly(t *testing.T) {
	x := nbaResearchFixture(t)
	b, _ := json.Marshal(x)
	if _, e := ReadNBAResearch(strings.NewReader(string(b) + ` {}`)); e == nil {
		t.Fatal("trailing object accepted")
	}
	x.Model.Profile = "presidential_nomination"
	b, _ = json.Marshal(x)
	if _, e := ReadNBAResearch(strings.NewReader(string(b))); e == nil {
		t.Fatal("wrong profile")
	}
	x = nbaResearchFixture(t)
	// Even hypothetical complete compatible tables never return the registry approval status.
	for i := range x.Model.Cases {
		x.Model.Cases[i].Polymarket = x.Model.Cases[0].Polymarket
		x.Model.Cases[i].Kalshi = x.Model.Cases[0].Kalshi
	}
	r, e := Assess(x.Model, nbaBinding(x))
	if e != nil || r.Status == "compatible_in_model" || !r.PayoutFloorKnown {
		t.Fatal(r, e)
	}
}

func TestNBAReviewedTermsEvidenceBinding(t *testing.T) {
	for _, kind := range []string{"hash", "url", "text", "missing_document", "wrong_evidence_hash", "wrong_evidence_url", "absent_excerpt"} {
		t.Run(kind, func(t *testing.T) {
			x := nbaResearchFixture(t)
			b := x.Binding()
			terms := *x.Terms
			b.NBATerms = &terms
			switch kind {
			case "hash":
				terms.SHA256 = strings.Repeat("0", 64)
			case "url":
				terms.URL = "https://assets.kalshi.com/contract_terms/CHANGED.pdf"
			case "text":
				terms.Text += " changed extraction"
			case "missing_document":
				b.NBATerms = nil
			case "wrong_evidence_hash":
				x.Model.Sources[6].DocumentSHA256 = strings.Repeat("0", 64)
			case "wrong_evidence_url":
				x.Model.Sources[6].URL = "https://example.com/terms.pdf"
			case "absent_excerpt":
				x.Model.Sources[6].Excerpt = "Invented payout rule."
			}
			if _, err := Assess(x.Model, b); err == nil {
				t.Fatal("changed or unbound terms accepted")
			}
		})
	}
}
func TestNBAReviewedOvertimeAndAbandonment(t *testing.T) {
	x := nbaResearchFixture(t)
	r, err := Assess(x.Model, x.Binding())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range r.Cases {
		if strings.HasSuffix(c.ID, "-overtime") && (c.Status != "aligned_in_model" || c.FirstPayout != "1.0000" || c.SecondPayout != "1.0000") {
			t.Fatal(c)
		}
		if c.ID == "abandoned-no-result" && (c.KalshiPayouts != nil || c.Status != "unresolved" || !strings.Contains(strings.Join(c.Reasons, " "), "sole discretion")) {
			t.Fatal(c)
		}
	}
}

func TestNBAArchivedPDFMatchesReviewedDigest(t *testing.T) {
	x := nbaResearchFixture(t)
	pdf, err := os.ReadFile("../../reports/sources/BASKETBALLGAMEWIN.pdf")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(pdf)
	if x.Terms == nil || hex.EncodeToString(digest[:]) != x.Terms.SHA256 {
		t.Fatal("archived PDF differs from reviewed source")
	}
}
