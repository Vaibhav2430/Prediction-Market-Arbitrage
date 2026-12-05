package completeset

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

func TestDepthFractionalFillsAndPriceSpecificFees(t *testing.T) {
	m, y, n, now := fixture()
	y.Asks = []models.TokenLevel{{Price: 4000, Size: 10500000}, {Price: 6000, Size: 100000000}}
	n.Asks = []models.TokenLevel{{Price: 5000, Size: 100000000}}
	r, e := AssessDepth(m, y, n, 20, now, time.Minute, 3*time.Second, 2)
	// YES: 10.5*.4+9.5*.6=9.9. Per-level fees .02520+.02280.
	// NO:20*.5=10, fee .05. Total=19.998; margin .002.
	if e != nil || r.Premium != "19.90000" || r.FeeEstimate != "0.09800" || r.TotalEstimate != "19.99800" || r.EstimatedDifference != "0.002000" || r.Status != "positive_candidate_needs_review" || r.VerifiedArbitrage {
		t.Fatal(r, e)
	}
	if r.Available != 10 || r.DepthAvailable != 100 || r.YesDepth.WeightedAverage != "0.4950000000" || len(r.YesDepth.Fills) != 2 || r.YesDepth.Fills[1].Shares != 9500000 {
		t.Fatal(r)
	}
	top, e := Assess(m, y, n, 20, now, time.Minute, 3*time.Second)
	if e != nil || top.Status != "insufficient_top_liquidity" || top.EstimatedDifference != "" {
		t.Fatal(top, e)
	}
}

func TestDepthPerLevelRounding(t *testing.T) {
	m, y, n, now := fixture()
	m.OrderMinNotional = json.RawMessage(`0.0001`)
	y.MinOrderSize, n.MinOrderSize = 1, 1
	y.TickSize = 1
	y.Asks = []models.TokenLevel{{Price: 1000, Size: 1}, {Price: 1001, Size: 999999}}
	n.Asks = []models.TokenLevel{{Price: 5000, Size: 1000000}}
	r, e := AssessDepth(m, y, n, 1, now, time.Minute, 3*time.Second, 2)
	if e != nil || r.YesDepth.Fills[0].Fee != "0.00001" || r.YesDepth.Fills[1].Fee != "0.00091" || r.FeeEstimate != "0.00342" {
		t.Fatal(r, e)
	}
}

func TestDepthCapacityBoundsAndMalformedLevels(t *testing.T) {
	for _, tc := range []struct {
		name    string
		levels  int
		asks    []models.TokenLevel
		wantErr bool
		status  string
	}{
		{"bounded", 1, []models.TokenLevel{{Price: 4000, Size: 1000000}, {Price: 5000, Size: 200000000}}, false, "insufficient_top_liquidity"},
		{"partial", 2, []models.TokenLevel{{Price: 4000, Size: 1000000}, {Price: 5000, Size: 1000000}}, false, "insufficient_depth_liquidity"},
		{"duplicate", 2, []models.TokenLevel{{Price: 4000, Size: 100000000}, {Price: 4000, Size: 1000000}}, true, ""},
		{"unsorted", 2, []models.TokenLevel{{Price: 4000, Size: 100000000}, {Price: 3000, Size: 1000000}}, true, ""},
		{"offtick", 2, []models.TokenLevel{{Price: 4000, Size: 100000000}, {Price: 4501, Size: 1000000}}, true, ""},
		{"endpoint", 2, []models.TokenLevel{{Price: 4000, Size: 100000000}, {Price: 10100, Size: 1000000}}, true, ""},
		{"negative", 2, []models.TokenLevel{{Price: 4000, Size: 100000000}, {Price: 5000, Size: -1}}, true, ""},
		{"invalid bound", 1001, []models.TokenLevel{{Price: 4000, Size: 100000000}}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, y, n, now := fixture()
			y.Asks = tc.asks
			r, e := AssessDepth(m, y, n, 100, now, time.Minute, 3*time.Second, tc.levels)
			if (e != nil) != tc.wantErr || (!tc.wantErr && r.Status != tc.status) || r.EstimatedDifference != "" || r.YesDepth != nil {
				t.Fatal(r, e)
			}
		})
	}
	m, y, n, now := fixture()
	y.Asks = []models.TokenLevel{{Price: 4000, Size: models.Shares(math.MaxInt64)}, {Price: 5000, Size: models.Shares(math.MaxInt64)}}
	r, e := AssessDepth(m, y, n, 100, now, time.Minute, 3*time.Second, 2)
	if e != nil || r.DepthAvailable != 150 || r.Premium != "90.00000" {
		t.Fatal(r, e)
	}
}

func TestDepthPreservesSafeguards(t *testing.T) {
	for _, mutate := range []func(*models.Market, *models.TokenBook, *models.TokenBook){
		func(m *models.Market, y, n *models.TokenBook) { y.AssetID = "wrong" },
		func(m *models.Market, y, n *models.TokenBook) { y.Timestamp = y.Timestamp.Add(-time.Hour) },
		func(m *models.Market, y, n *models.TokenBook) { n.Timestamp = n.Timestamp.Add(-10 * time.Second) },
		func(m *models.Market, y, n *models.TokenBook) { m.FeesEnabled = nil },
		func(m *models.Market, y, n *models.TokenBook) { m.OrderMinNotional = json.RawMessage(`1000`) },
		func(m *models.Market, y, n *models.TokenBook) { y.MinOrderSize = 200000000 },
	} {
		m, y, n, now := fixture()
		mutate(&m, &y, &n)
		r, e := AssessDepth(m, y, n, 100, now, time.Minute, 3*time.Second, 20)
		if e != nil || r.EstimatedDifference != "" || r.TotalEstimate != "" {
			t.Fatal(r, e)
		}
	}
}

func TestDepthSizingCumulativeNotionalAndCaps(t *testing.T) {
	m, y, n, _ := fixture()
	y.Asks = []models.TokenLevel{{Price: 1000, Size: 1000000}, {Price: 5000, Size: 100000000}}
	n.Asks = []models.TokenLevel{{Price: 5000, Size: 100000000}}
	s := SelectDepthQuantity(m, y, n, 100, 2)
	// YES at 10 shares costs 4.6; at 11 costs 5.1. NO needs 10.
	if s.Selected != 11 || s.DepthAvailable != 100 || s.Available != 1 {
		t.Fatal(s)
	}
	if s := SelectDepthQuantity(m, y, n, 10, 2); s.Selected != 0 {
		t.Fatal(s)
	}
	if s := SelectDepthQuantity(m, y, n, 100, 1); s.Selected != 0 {
		t.Fatal(s)
	}
	n.Asks[0].Size = 10000000 // NO capacity below required common size.
	if s := SelectDepthQuantity(m, y, n, 100, 2); s.Selected != 0 {
		t.Fatal(s)
	}
}

func TestDepthAllowsOneCollateralAtLaterLevel(t *testing.T) {
	m, y, n, now := fixture()
	m.FeesEnabled = boolp(false)
	y.Asks = []models.TokenLevel{{Price: 4000, Size: 10000000}, {Price: 10000, Size: 100000000}}
	r, e := AssessDepth(m, y, n, 20, now, time.Minute, 3*time.Second, 2)
	if e != nil || r.Premium != "24.00000" || r.FeeEstimate != "0.00000" || r.Status != "non_positive_estimate" {
		t.Fatal(r, e)
	}
}
