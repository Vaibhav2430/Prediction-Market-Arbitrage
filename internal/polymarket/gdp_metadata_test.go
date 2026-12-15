package polymarket

import "testing"

func TestBracketLabelIsPreservedWithoutChangingOutcomeDirection(t *testing.T) {
	market, include, err := parseMarket(record(map[string]any{"groupItemTitle": "≥4.0%"}))
	if err != nil || !include || market.GroupItemTitle != "≥4.0%" {
		t.Fatal(market, include, err)
	}
	yes, no, binary := market.YesNoOutcomes()
	if !binary || yes.Name != "Yes" || no.Name != "No" {
		t.Fatal("group label changed YES/NO outcomes")
	}
}
