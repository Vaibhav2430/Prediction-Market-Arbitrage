package main

import (
	"bytes"
	"context"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/shortlist"
	"strings"
	"testing"
)

func TestInvalidFlagsBeforeNetwork(t *testing.T) {
	for _, args := range [][]string{{"-format", "yaml"}, {"-clarification-pages", "0"}, {"-timeout", "0"}, {"unexpected"}} {
		if e := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); e == nil {
			t.Fatal("invalid arguments accepted")
		}
	}
}
func TestTextOutputDisclosesResearchLimits(t *testing.T) {
	var b bytes.Buffer
	r := shortlist.Report{Note: "Manual interpretations only", Results: []shortlist.Result{{Rank: 1, Pair: shortlist.Pair{ID: "test"}, Status: "collection_incomplete", Errors: []string{"timeout"}}}}
	if e := printReport(&b, r); e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"MANUAL REVIEW ONLY", "collection_incomplete", "timeout", "No pricing, approval"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal("missing disclosure", s)
		}
	}
}
