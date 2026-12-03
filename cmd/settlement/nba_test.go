package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/settlement"
)

func TestNBAOfflineCLIUsesTeamNamesAndUnknownFairPrice(t *testing.T) {
	var out, errOut bytes.Buffer
	e := run(context.Background(), []string{"-nba", "-offline", "-nba-model", "../../data/nba-settlement-model.json"}, &out, &errOut)
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"Jazz", "Trail Blazers", "cancelled-no-result", "Overall modeled payout floor: unknown.", "$0.5000", "unresolved", "No registry approval"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal("missing", want)
		}
	}
	out.Reset()
	e = run(context.Background(), []string{"-nba", "-offline", "-nba-model", "../../data/nba-settlement-model.json", "-format", "json"}, &out, &errOut)
	var r settlement.Report
	if e != nil || json.Unmarshal(out.Bytes(), &r) != nil || r.Profile != "nba_game" || r.PayoutFloorKnown || r.NBAMapping.SelectedLabel != "Jazz" {
		t.Fatal(e, out.String())
	}
}

type failedNBAWriter struct{}

func (failedNBAWriter) Write([]byte) (int, error) { return 0, fmt.Errorf("write failed") }
func TestNBARenderPropagatesWriterFailure(t *testing.T) {
	if e := renderNBA(failedNBAWriter{}, settlement.Report{}); e == nil {
		t.Fatal("write failure hidden")
	}
}

func TestNBAChangedRulesWithholdSavedTable(t *testing.T) {
	f, e := os.Open("../../data/nba-settlement-model.json")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	x, e := settlement.ReadNBAResearch(f)
	if e != nil {
		t.Fatal(e)
	}
	r, e := settlement.Assess(x.Model, x.Binding())
	if e != nil {
		t.Fatal(e)
	}
	current := checkNBARules(r, x.Polymarket, x.Kalshi, x.Terms)
	if current.Status != "needs_review" || len(current.Cases) != 10 {
		t.Fatal(current)
	}
	x.Kalshi.RulesSecondary += " Changed abandonment interpretation."
	current = checkNBARules(r, x.Polymarket, x.Kalshi, x.Terms)
	if current.Status != "rules_changed" || len(current.Cases) != 0 || current.PayoutFloorKnown || current.FirstMinimum != "" || current.Aligned != 0 {
		t.Fatal(current)
	}
}

func TestNBAChangedTermsWithholdSavedTable(t *testing.T) {
	f, err := os.Open("../../data/nba-settlement-model.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	x, err := settlement.ReadNBAResearch(f)
	if err != nil {
		t.Fatal(err)
	}
	r, err := settlement.Assess(x.Model, x.Binding())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"digest", "link"} {
		terms := *x.Terms
		if kind == "digest" {
			terms.SHA256 = strings.Repeat("0", 64)
		} else {
			terms.URL = "https://assets.kalshi.com/contract_terms/NEW.pdf"
		}
		current := checkNBARules(r, x.Polymarket, x.Kalshi, &terms)
		if current.Status != "rules_changed" || len(current.Cases) != 0 || current.PayoutFloorKnown || current.Aligned != 0 || current.CurrentRulesFingerprint == r.RulesFingerprint {
			t.Fatal(current)
		}
	}
}
