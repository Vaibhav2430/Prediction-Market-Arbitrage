package main

import (
	"bytes"
	"context"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/discovery"
	"strings"
	"testing"
)

func TestInvalidDiscoveryFlags(t *testing.T) {
	for _, args := range [][]string{{"-pages", "0"}, {"-top", "11"}, {"-format", "yaml"}, {"-horizon", "3000h"}, {"-timeout", "0"}, {"unexpected"}} {
		if e := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); e == nil {
			t.Fatal("invalid args accepted")
		}
	}
}
func TestEmptyReportDoesNotClaimAbsenceOrEquivalence(t *testing.T) {
	var b bytes.Buffer
	if e := printReport(&b, discovery.Report{}, true); e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"NEEDS MANUAL REVIEW", "bounded sample", "No saved shortlist/registry changes", "Scan only"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal("missing limit", s)
		}
	}
}
