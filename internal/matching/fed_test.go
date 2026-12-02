package matching

import (
	"context"
	"strings"
	"testing"
)

func TestFedDecisionPredicates(t *testing.T) {
	for _, tc := range []struct{ title, action, amount, boundary string }{
		{"Will the Fed decrease interest rates by 50+ bps after the December 2026 meeting?", "cut", "50", "gte"},
		{"Will the Federal Reserve Cut rates by >25bps at their December 2026 meeting?", "cut", "25", "gt"},
		{"Will the Federal Reserve Hike rates by 0bps at their December 2026 meeting?", "hold", "0", "eq"},
		{"Will there be no change in Fed interest rates after the December 2026 meeting?", "hold", "0", "eq"},
		{"Will the Fed increase interest rates by 25 bps after the December 2026 meeting?", "hike", "25", "eq"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			f := Extract(Contract{Title: tc.title, RulesPrimary: "Example: above 100 or below 5; rates are rounded up to the nearest 25."})
			if f.Fed == nil || f.Fed.Meeting != "2026-12" || f.Fed.Action != tc.action || f.Fed.Amount != tc.amount || f.Fed.Boundary != tc.boundary {
				t.Fatalf("%+v", f)
			}
		})
	}
}
func TestFedConflictsAndUnknowns(t *testing.T) {
	base := Contract{Title: "Will the Fed increase interest rates by 25 bps after the December 2026 meeting?"}
	for _, tc := range []struct{ title, reason string }{
		{"Will the Fed increase interest rates by 25 bps after the January 2027 meeting?", "fed_meeting"},
		{"Will the Fed decrease interest rates by 25 bps after the December 2026 meeting?", "fed_action"},
		{"Will the Fed increase interest rates by 50+ bps after the December 2026 meeting?", "fed_basis_points"},
		{"Will the Fed increase interest rates by >25 bps after the December 2026 meeting?", "fed_boundary"},
	} {
		if !strings.Contains(strings.Join(Conflicts(Extract(base), Extract(Contract{Title: tc.title})), ","), tc.reason) {
			t.Fatal(tc)
		}
	}
	f := Extract(base)
	if f.Fed.Instrument != "" || f.Fed.Exception != "" || !strings.Contains(strings.Join(f.Unknown, ","), "Fed exception policy") {
		t.Fatal(f)
	}
	if Extract(Contract{Title: "Will no one dissent the December Fed decision?"}).Fed != nil {
		t.Fatal("dissent treated as rate decision")
	}
	f = Extract(Contract{Title: "Will the Fed increase interest rates by 25 bps?", Deadline: "2026-12-09T19:00:00Z"})
	if f.Fed.Meeting != "" {
		t.Fatal("meeting invented from deadline")
	}
}
func TestFedExceptionConflictAndNoApproval(t *testing.T) {
	p := Contract{Title: "Will the Fed increase interest rates by 25 bps after the December 2026 meeting?", RulesPrimary: "If no statement is released by the end date of the next scheduled meeting, this market will resolve to the No change bracket."}
	k := Contract{Title: p.Title, RulesSecondary: "If the scheduled FOMC meeting is canceled and does not occur on its scheduled date, Fed maintains rate resolves to Yes."}
	pairs, _, stats, e := FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{Threshold: .45, Top: 5, RulesFirst: true})
	if e != nil || len(pairs) != 0 || stats.RejectionReasons["fed_exception_policy"] != 1 {
		t.Fatalf("%+v %v", stats, e)
	}
	p.RulesPrimary = ""
	k.RulesSecondary = ""
	pairs, _, _, e = FindDetailed(context.Background(), []Contract{p}, []Contract{k}, Options{Threshold: .45, Top: 5, RulesFirst: true})
	if e != nil || len(pairs) != 1 || pairs[0].Status != "needs_review" || len(pairs[0].Warnings) == 0 {
		t.Fatalf("%+v %v", pairs, e)
	}
}

func TestFedMeetingRangeIsNotDecisionDayConflict(t *testing.T) {
	p := Contract{Title: "Will the Fed increase interest rates by 25 bps after the December 2026 meeting?", RulesPrimary: "The FOMC meeting is scheduled for December 8-9, 2026."}
	k := Contract{Title: p.Title, RulesPrimary: "If the Federal Reserve does a Hike of 25bps on December 09, 2026, then the market resolves to Yes."}
	if reasons := Conflicts(Extract(p), Extract(k)); len(reasons) != 0 {
		t.Fatal(reasons)
	}
}
