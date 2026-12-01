package shortlist

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestConfigRejectsUnknownFieldsAndUnboundClaims(t *testing.T) {
	cfg, _ := fixture()
	b, _ := json.Marshal(cfg)
	if _, e := Read(strings.NewReader(string(b))); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{strings.TrimSuffix(string(b), "}") + `,"approved":true}`, string(b) + ` {}`, `{"version":1,"scope":"x","pairs":[]}`} {
		if _, e := Read(strings.NewReader(bad)); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
	cfg.Pairs[0].Review = &Review{EvidenceFingerprint: strings.Repeat("a", 64), Checks: []Check{{Dimension: "cancellation", Verdict: "aligned", Reason: "Unsupported"}}}
	b, _ = json.Marshal(cfg)
	if _, e := Read(strings.NewReader(string(b))); e == nil {
		t.Fatal("one-sided/unbacked claim accepted")
	}
}
func TestDocumentSourcesCannotRedirectToArbitraryHosts(t *testing.T) {
	for _, u := range []string{"http://docs.polymarket.com/concepts/resolution.md", "https://docs.polymarket.com.evil.test/concepts/x", "https://user@help.kalshi.com/en/articles/x", "https://help.kalshi.com:443/en/articles/x", "https://kalshi-public-docs.s3.amazonaws.com/private.pdf", "https://docs.polymarket.com/concepts/x?secret=1"} {
		if AllowedDocument(u) {
			t.Fatal("untrusted URL accepted", u)
		}
	}
	if !AllowedDocument("https://kalshi-public-docs.s3.amazonaws.com/regulatory/rulebook/test.pdf") {
		t.Fatal("official rulebook rejected")
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDocumentHTTPAndPDFValidation(t *testing.T) {
	c := NewDocumentClient()
	c.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("<html>not a PDF</html>")), Request: r}, nil
	})
	if _, e := c.Read(context.Background(), "https://kalshi-public-docs.s3.amazonaws.com/regulatory/rulebook/test.pdf"); e == nil {
		t.Fatal("HTML mistaken for binding PDF")
	}
	c.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://example.com/leak"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	if _, e := c.Read(context.Background(), "https://docs.polymarket.com/concepts/resolution.md"); e == nil {
		t.Fatal("redirect to arbitrary host accepted")
	}
	c.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("rate limited")), Request: r}, nil
	})
	if _, e := c.Read(context.Background(), "https://docs.polymarket.com/concepts/resolution.md"); e == nil {
		t.Fatal("rate limit hidden")
	}
}

func TestDailyTemperatureReviewRequiresMeasurementAndFallbackDimensions(t *testing.T) {
	names := Dimensions("daily_temperature")
	if len(names) != 12 {
		t.Fatalf("dimensions=%v", names)
	}
	for _, required := range []string{"observation_station", "temperature_measurement", "rounding", "missing_data"} {
		found := false
		for _, name := range names {
			if name == required {
				found = true
			}
		}
		if !found {
			t.Fatal("missing weather review dimension", required)
		}
	}
	cfg, _ := fixture()
	cfg.Pairs[0].Family = "daily_temperature"
	cfg.Pairs[0].Review = &Review{EvidenceFingerprint: strings.Repeat("a", 64), Checks: []Check{{Dimension: "temperature_measurement", Verdict: "unresolved", Reason: "No equivalence assertion"}}}
	b, _ := json.Marshal(cfg)
	if _, e := Read(strings.NewReader(string(b))); e != nil {
		t.Fatal(e)
	}
}
