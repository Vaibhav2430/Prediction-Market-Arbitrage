package completeset

import (
	"encoding/json"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"strings"
	"testing"
	"time"
)

func sellFixture() (models.Market, models.TokenBook, models.TokenBook, time.Time) {
	m, y, n, now := fixture()
	y.Asks = nil
	n.Asks = nil
	y.Bids = []models.TokenLevel{{Price: 6000, Size: 200000000}}
	n.Bids = []models.TokenLevel{{Price: 5000, Size: 150000000}}
	return m, y, n, now
}
func TestSellNetProceedsAndConditionalInventory(t *testing.T) {
	m, y, n, now := sellFixture()
	r, e := AssessSell(m, y, n, 100, now, time.Minute, 3*time.Second, 50)
	if e != nil || r.GrossProceeds != "110.0000000000" || r.Fees != "0.49000" || r.NetProceeds != "109.5100000000" || r.Difference != "9.5100000000" || r.Status != "positive_candidate_needs_inventory_review" || r.VerifiedArbitrage || !strings.Contains(r.InventoryStatus, "unverified") {
		t.Fatal(r, e)
	}
	// Asks are empty: selling must not rely on buy-side availability.
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "cash_fee_cost_estimate") || strings.Contains(string(data), "share_fee") {
		t.Fatal(string(data))
	}
	m.FeesEnabled = boolp(false)
	r, e = AssessSell(m, y, n, 100, now, time.Minute, 3*time.Second, 50)
	if e != nil || r.Fees != "0.00000" || r.Difference != "10.0000000000" {
		t.Fatal(r, e)
	}
}
func TestSellPartialLevelsAndPriceSpecificFees(t *testing.T) {
	m, y, n, now := sellFixture()
	y.Bids = []models.TokenLevel{{Price: 6000, Size: 10500000}, {Price: 4000, Size: 100000000}}
	r, e := AssessSell(m, y, n, 20, now, time.Minute, 3*time.Second, 2)
	if e != nil || r.GrossProceeds != "20.1000000000" || r.Fees != "0.09800" || r.NetProceeds != "20.0020000000" || r.Difference != "0.0020000000" || r.YesDepth.WeightedAverage != "0.5050000000" || r.YesDepth.Fills[1].Shares != 9500000 {
		t.Fatal(r, e)
	}
	r, e = AssessSell(m, y, n, 20, now, time.Minute, 3*time.Second, 1)
	if e != nil || r.Status != "insufficient_bid_liquidity" || r.Difference != "" || r.NetProceeds != "" {
		t.Fatal(r, e)
	}
}
func TestSellRequiresBothActualBidsAndValidDescendingDepth(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bids      []models.TokenLevel
		wantError bool
	}{
		{"missing", nil, false},
		{"ascending", []models.TokenLevel{{Price: 4000, Size: 100000000}, {Price: 6000, Size: 100000000}}, true},
		{"duplicate", []models.TokenLevel{{Price: 6000, Size: 100000000}, {Price: 6000, Size: 100000000}}, true},
		{"offtick", []models.TokenLevel{{Price: 6001, Size: 100000000}}, true},
		{"zero", []models.TokenLevel{{Price: 0, Size: 100000000}}, true},
		{"negative size", []models.TokenLevel{{Price: 6000, Size: -1}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, y, n, now := sellFixture()
			y.Bids = tc.bids
			r, e := AssessSell(m, y, n, 100, now, time.Minute, 3*time.Second, 50)
			if (e != nil) != tc.wantError || r.Difference != "" || r.NetProceeds != "" {
				t.Fatal(r, e)
			}
			if tc.name == "missing" && r.Status != "missing_bid" {
				t.Fatal(r)
			}
		})
	}
}
func TestSellPreservesAllSnapshotAndMetadataGates(t *testing.T) {
	tests := []struct {
		name, status string
		mutate       func(*models.Market, *models.TokenBook, *models.TokenBook)
	}{
		{"stale", "stale_or_invalid_snapshot", func(m *models.Market, y, n *models.TokenBook) { y.Timestamp = y.Timestamp.Add(-time.Hour) }},
		{"receipt future", "stale_or_invalid_snapshot", func(m *models.Market, y, n *models.TokenBook) { y.ReceivedAt = y.ReceivedAt.Add(time.Hour) }},
		{"skew", "snapshot_skew", func(m *models.Market, y, n *models.TokenBook) { n.Timestamp = n.Timestamp.Add(-10 * time.Second) }},
		{"asset", "identity_mismatch", func(m *models.Market, y, n *models.TokenBook) { y.AssetID = "wrong" }},
		{"condition", "identity_mismatch", func(m *models.Market, y, n *models.TokenBook) { n.ConditionID = "0x" + strings.Repeat("b", 64) }},
		{"negative risk", "negative_risk_mismatch", func(m *models.Market, y, n *models.TokenBook) { y.NegativeRisk = true }},
		{"readiness", "market_not_ready", func(m *models.Market, y, n *models.TokenBook) { m.AcceptingOrders = boolp(false) }},
		{"unknown fees", "fees_unknown", func(m *models.Market, y, n *models.TokenBook) { m.FeesEnabled = nil }},
		{"unknown exponent", "fees_unknown", func(m *models.Market, y, n *models.TokenBook) { m.FeeExponent = nil }},
		{"share minimum", "below_minimum", func(m *models.Market, y, n *models.TokenBook) { y.MinOrderSize = 101000000 }},
		{"notional minimum", "below_minimum", func(m *models.Market, y, n *models.TokenBook) { m.OrderMinNotional = json.RawMessage(`1000`) }},
		{"missing minimum", "minimum_unknown", func(m *models.Market, y, n *models.TokenBook) { m.OrderMinNotional = nil }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, y, n, now := sellFixture()
			tc.mutate(&m, &y, &n)
			r, e := AssessSell(m, y, n, 100, now, time.Minute, 3*time.Second, 50)
			if e != nil || r.Status != tc.status || r.NetProceeds != "" || r.Difference != "" || r.YesDepth != nil {
				t.Fatal(r, e)
			}
		})
	}
}
func TestSellSizingAndNonPositiveResult(t *testing.T) {
	m, y, n, now := sellFixture()
	y.Bids = []models.TokenLevel{{Price: 6000, Size: 1000000}, {Price: 4000, Size: 100000000}}
	sizing := SelectSellQuantity(m, y, n, 100, 2)
	// YES needs 12 shares: .6+11*.4=5. NO needs ten shares.
	if sizing.Selected != 12 || sizing.Available != 101 {
		t.Fatal(sizing)
	}
	if s := SelectSellQuantity(m, y, n, 11, 2); s.Selected != 0 {
		t.Fatal(s)
	}
	r, e := AssessSell(m, y, n, 12, now, time.Minute, 3*time.Second, 2)
	if e != nil || r.Status != "non_positive_estimate" || r.Difference != "-1.0588000000" {
		t.Fatal(r, e)
	}
}
