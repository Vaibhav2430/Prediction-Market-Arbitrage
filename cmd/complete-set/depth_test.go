package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

func TestDepthSnapshotAutoSizeAndFailureGate(t *testing.T) {
	m, _ := cliFixture()
	now := time.Now().UTC()
	book := models.TokenBook{AssetID: "11", ConditionID: m.ConditionID, Hash: "h", Timestamp: now, ReceivedAt: now, TickSize: 100, MinOrderSize: 5000000, Asks: []models.TokenLevel{{Price: 1000, Size: 1000000}, {Price: 5000, Size: 100000000}}}
	no := book
	no.AssetID = "22"
	no.Asks = []models.TokenLevel{{Price: 5000, Size: 100000000}}
	o := options{quantity: 100, depthLevels: 2, autoSize: true, maxAutoQuantity: 100, maxAge: time.Minute, maxSkew: 3 * time.Second}
	s := snapshot{market: m, y: book, n: no}
	r, e := assessSnapshot(s, o, now)
	if e != nil || r.Quantity != 11 || r.Sizing.Selected != 11 || r.TotalEstimate == "" {
		t.Fatal(r, e)
	}
	o.depthLevels = 1
	top, e := assessSnapshot(s, o, now)
	if e != nil || top.EstimatedDifference != "" {
		t.Fatal(top, e)
	}
	o.depthLevels = 2
	s.status = "book_unavailable"
	s.reason = "partial response failed"
	r, e = assessSnapshot(s, o, now)
	if e != nil || r.EstimatedDifference != "" || r.YesDepth != nil {
		t.Fatal(r, e)
	}
}

func TestDepthFlagBounds(t *testing.T) {
	for _, value := range []string{"0", "-1", "1001"} {
		var out bytes.Buffer
		err := run(context.Background(), []string{"-depth-levels", value}, &out, &out)
		if err == nil || strings.Contains(out.String(), "markets evaluated") {
			t.Fatal(value, err, out.String())
		}
	}
}

type depthBooks struct{ market models.Market }

func (b depthBooks) FetchOrderBook(ctx context.Context, id string) (models.TokenBook, error) {
	book, e := (fakeBooks{market: b.market}).FetchOrderBook(ctx, id)
	book.Asks = []models.TokenLevel{{Price: 4000, Size: 1000000}, {Price: 5000, Size: 200000000}}
	return book, e
}
func TestDepthReportsSameSnapshotCoverageWithoutExtraRequests(t *testing.T) {
	m, o := cliFixture()
	o.depthLevels = 2
	var out bytes.Buffer
	if e := execute(context.Background(), fakeGamma{m}, depthBooks{m}, o, &out); e != nil {
		t.Fatal(e)
	}
	r := decodeReport(t, &out)
	if r.BestAskPriced != 0 || r.AdditionalDepthPriced != 1 || r.Summary.Priced != 1 || r.BookRequests != 2 || r.GammaRequests != 1 || r.Results[0].YesDepth == nil {
		t.Fatal(r)
	}
	out.Reset()
	if e := render(&out, r); e != nil || !strings.Contains(out.String(), "Weighted average YES:") || !strings.Contains(out.String(), "additional depth-priced: 1") {
		t.Fatal(out.String(), e)
	}
}
