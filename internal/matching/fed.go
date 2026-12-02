package matching

import (
	"fmt"
	"regexp"
	"strings"
)

// FedDecision describes wording only. Even matching fields do not prove equal payouts.
type FedDecision struct {
	Meeting    string `json:"meeting,omitempty"`
	Action     string `json:"action,omitempty"`
	Amount     string `json:"basis_points,omitempty"`
	Boundary   string `json:"boundary,omitempty"`
	Instrument string `json:"instrument,omitempty"`
	Exception  string `json:"exception_policy,omitempty"`
	Rounding   string `json:"rounding_policy,omitempty"`
}

var fedName = regexp.MustCompile(`(?i)\b(fed|federal reserve|fomc)\b`)
var fedRate = regexp.MustCompile(`(?i)\b(interest rates?|rates?|federal funds)\b`)
var fedChange = regexp.MustCompile(`(?i)\b(increase|decrease|hike|cut)\s+(?:interest\s+)?rates?\s+by\s*(>|>=|≥)?\s*([0-9]+(?:\.[0-9]+)?)(\+)?\s*bps\b`)

func extractFed(c Contract, f *Facts) {
	if !fedName.MatchString(c.Title) || !fedRate.MatchString(c.Title) {
		return
	}
	f.Subject = "fed_rate_decision"
	// A two-day meeting range is not a single observation instant. Preserve raw
	// wording for review rather than comparing its first day with decision day.
	f.Observation = Observation{}
	delete(f.Evidence, "observation_date")
	delete(f.Evidence, "observation_clock")
	d := &FedDecision{}
	f.Fed = d
	f.Evidence["fed_title"] = c.Title
	// Meeting identity comes from explicit wording, never trading close times or tickers.
	meetings := map[string]bool{}
	for _, text := range []string{c.Title, strings.Split(c.RulesPrimary, "\n\n")[0]} {
		for _, m := range monthlyPeriodPattern.FindAllStringSubmatch(text, -1) {
			months := map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
			meetings[fmt.Sprintf("%s-%02d", m[2], months[strings.ToLower(m[1][:3])])] = true
		}
	}
	if len(meetings) == 1 {
		for m := range meetings {
			d.Meeting = m
		}
	}
	title := strings.ToLower(c.Title)
	if strings.Contains(title, "no change") || strings.Contains(title, "maintains rate") {
		d.Action, d.Amount, d.Boundary = "hold", "0", "eq"
	} else if m := fedChange.FindStringSubmatch(c.Title); m != nil {
		d.Action = "hike"
		if strings.EqualFold(m[1], "cut") || strings.EqualFold(m[1], "decrease") {
			d.Action = "cut"
		}
		d.Amount, _ = normalizedAmount(m[3])
		d.Boundary = "eq"
		if m[2] == ">" {
			d.Boundary = "gt"
		} else if m[2] != "" || m[4] != "" {
			d.Boundary = "gte"
		}
		if d.Amount == "0" && d.Boundary == "eq" {
			d.Action = "hold"
		}
	}
	// Do not run generic amount extraction against explanatory examples or fallback prose.
	f.Kind, f.Direction, f.Lower, f.Upper = "", "", "", ""
	if d.Action != "" {
		f.Kind = "fed_change"
		f.Direction = d.Action + ":" + d.Boundary
		f.Lower = d.Amount
	}
	rules := strings.ToLower(c.RulesPrimary + " " + c.RulesSecondary)
	if strings.Contains(rules, "upper bound") && strings.Contains(rules, "target federal funds") {
		d.Instrument = "target_range_upper_bound"
	}
	if strings.Contains(rules, "rounded up to the nearest 25") {
		d.Rounding = "round_up_25bps"
	}
	if strings.Contains(rules, "if no statement is released by the end date of the next scheduled meeting") {
		d.Exception = "next_meeting_no_statement_hold"
	}
	if strings.Contains(rules, "meeting is canceled and does not occur on its scheduled date") {
		d.Exception = "scheduled_date_cancellation_hold"
	}
	if d.Exception != "" {
		f.Evidence["fed_exception"] = c.RulesPrimary + "\n" + c.RulesSecondary
	}
	if d.Rounding != "" {
		f.Evidence["fed_rounding"] = c.RulesPrimary
	}
}
