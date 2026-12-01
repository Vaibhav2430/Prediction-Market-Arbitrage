package polymarket

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClarificationFilterIdentityAndCanonicalRecords(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/market-clarifications" || r.URL.Query().Get("event_id") != "30829" || r.URL.Query().Get("offset") != "100" {
			t.Errorf("wrong request: %s", r.URL)
		}
		fmt.Fprint(w, `[{"id":9007199254740993,"eventId":30829,"marketId":559652,"content":"Official clarification","state":"success"}]`)
	}))
	defer server.Close()
	c := &Client{baseURL: server.URL, httpClient: server.Client()}
	p, e := c.FetchClarifications(context.Background(), "event_id", "30829", 1, 100)
	if e != nil || !p.HasMore || len(p.Records) != 1 || !strings.Contains(string(p.Records[0]), "9007199254740993") {
		t.Fatalf("page=%+v err=%v", p, e)
	}
}
func TestClarificationFailuresAreNotEmptySuccess(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `[{"id":1,"marketId":999,"content":"Wrong market"}]`, `[{"id":1,"content":"Missing identity"}]`, `[{"marketId":123,"content":"Missing ID"}]`, `[{"id":1,"marketId":123,"content":""}]`, `[] []`} {
		t.Run(body, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
			defer s.Close()
			c := &Client{baseURL: s.URL, httpClient: s.Client()}
			if _, e := c.FetchClarifications(context.Background(), "market_id", "123", 100, 0); e == nil {
				t.Fatal("malformed/foreign response accepted")
			}
		})
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }))
	defer s.Close()
	c := &Client{baseURL: s.URL, httpClient: s.Client()}
	if _, e := c.FetchClarifications(context.Background(), "market_id", "123", 100, 0); e == nil {
		t.Fatal("HTTP failure hidden")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := c.FetchClarifications(ctx, "market_id", "123", 100, 0); e == nil {
		t.Fatal("cancellation hidden")
	}
	for _, filter := range []string{"other", "question_id"} {
		if _, e := c.FetchClarifications(context.Background(), filter, "123", 100, 0); e == nil {
			t.Fatal("invalid filter accepted")
		}
	}
}
func TestClarificationEmptySuccessfulPage(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) }))
	defer s.Close()
	c := &Client{baseURL: s.URL, httpClient: s.Client()}
	p, e := c.FetchClarifications(context.Background(), "market_id", "123", 100, 0)
	if e != nil || p.HasMore || p.Records == nil {
		t.Fatalf("%+v %v", p, e)
	}
}
