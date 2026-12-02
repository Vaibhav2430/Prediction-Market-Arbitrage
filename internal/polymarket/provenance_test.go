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
