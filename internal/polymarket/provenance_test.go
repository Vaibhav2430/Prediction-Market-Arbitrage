package polymarket

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchPreservesVerifiedEventAndQuestionIDs(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"events":[{"id":9007199254740993,"title":"Event","markets":[%s]}],"pagination":{"hasMore":false}}`, record(map[string]any{"questionID": "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}))
	}))
	defer s.Close()
	c := &Client{baseURL: s.URL, httpClient: s.Client()}
	page, e := c.SearchActiveMarkets(context.Background(), "test", 5, 1)
	if e != nil || len(page.Markets) != 1 || len(page.Markets[0].EventIDs) != 1 || page.Markets[0].EventIDs[0] != "9007199254740993" || page.Markets[0].QuestionID == "" {
		t.Fatalf("%+v %v", page, e)
	}
}

func TestTeamMoneylineTypeAndAssetAlignmentPreserved(t *testing.T) {
	m, include, e := parseMarket([]byte(record(map[string]any{"sportsMarketType": "moneyline", "outcomes": `["Jazz","Trail Blazers"]`, "clobTokenIds": `["11","22"]`})))
	if e != nil || !include || m.SportsMarketType != "moneyline" || m.Outcomes[0].TokenID != "11" || m.Outcomes[1].Name != "Trail Blazers" {
		t.Fatal(m, include, e)
	}
	if _, _, ok := m.YesNoOutcomes(); ok {
		t.Fatal("team outcomes became YES/NO")
	}
}
