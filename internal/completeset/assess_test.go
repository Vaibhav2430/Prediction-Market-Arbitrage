package completeset

import (
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

func boolp(v bool) *bool { return &v }
func fixture() (models.Market, models.TokenBook, models.TokenBook, time.Time) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	exponent := 1
	m := models.Market{ID: "1", Question: "Example binary contract", ProtocolVersion: "v1", ConditionID: "0x" + strings.Repeat("a", 64), AcceptingOrders: boolp(true), OrderBookEnabled: boolp(true), Archived: boolp(false), NegativeRisk: boolp(false), OrderMinNotional: json.RawMessage(`5`), FeesEnabled: boolp(true), FeeRate: json.RawMessage(`"0.01"`), FeeExponent: &exponent, FeeTakerOnly: boolp(true), Outcomes: []models.Outcome{{Name: "No", TokenID: "22"}, {Name: "Yes", TokenID: "11"}}}
	y := models.TokenBook{AssetID: "11", ConditionID: m.ConditionID, Asks: []models.TokenLevel{{Price: 4000, Size: 200000000}}, Timestamp: now.Add(-time.Second), ReceivedAt: now, Hash: "yes", TickSize: 100, MinOrderSize: 5000000}
	n := y
	n.AssetID = "22"
	n.Hash = "no"
	n.Asks = []models.TokenLevel{{Price: 5000, Size: 150000000}}
	return m, y, n, now
}
func TestFeeArithmeticAndInventoryTreatments(t *testing.T) {
	m, y, n, now := fixture()
	r, e := Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.Premium != "90.00000" || r.FeeEstimate != "0.49000" || r.TotalEstimate != "90.49000" || r.CashFeeDifference != "9.510000" || r.NetBalancedShares != "99.400000" || r.ConservativeDifference != "9.400000" || r.Status != "positive_candidate_needs_review" || r.VerifiedArbitrage || r.Available != 150 {
		t.Fatal(r, e)
	}
	m.FeesEnabled = boolp(false)
	r, e = Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.TotalEstimate != "90.00000" || r.ConservativeDifference != "10.000000" {
		t.Fatal(r, e)
	}
	n.Asks[0].Price = 6000
	r, e = Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.Status != "non_positive_estimate" || r.ConservativeDifference != "0.000000" {
		t.Fatal(r, e)
	}
	m.FeesEnabled = boolp(true)
	r, e = Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.Status != "non_positive_estimate" || r.ConservativeDifference != "-0.600000" {
		t.Fatal(r, e)
	}
}
func TestWithholdsOnMissingOrInvalidInputs(t *testing.T) {
	for _, kind := range []string{"stale", "future", "receipt", "skew", "receipt_skew", "identity", "duplicate_assets", "negative_risk", "missing_neg_risk", "not_ready", "minimum_notional", "minimum_shares", "unknown_minimum", "insufficient", "missing_ask", "unknown_fee", "exponent", "taker_only", "version", "missing_hash"} {
		t.Run(kind, func(t *testing.T) {
			m, y, n, now := fixture()
			q := int64(100)
			switch kind {
			case "stale":
				y.Timestamp = now.Add(-2 * time.Minute)
			case "future":
				y.Timestamp = now.Add(time.Minute)
			case "receipt":
				y.ReceivedAt = now.Add(-2 * time.Minute)
			case "skew":
				y.Timestamp = now.Add(-20 * time.Second)
			case "receipt_skew":
				y.ReceivedAt = now.Add(-10 * time.Second)
				y.Timestamp = y.ReceivedAt
			case "identity":
				n.ConditionID = "wrong"
			case "duplicate_assets":
				m.Outcomes[0].TokenID = "11"
			case "negative_risk":
				n.NegativeRisk = true
			case "missing_neg_risk":
				m.NegativeRisk = nil
			case "not_ready":
				m.AcceptingOrders = nil
			case "minimum_notional":
				q = 5
			case "minimum_shares":
				y.MinOrderSize = 101000000
			case "unknown_minimum":
				m.OrderMinNotional = nil
			case "insufficient":
				n.Asks[0].Size = 99000000
			case "missing_ask":
				n.Asks = nil
			case "unknown_fee":
				m.FeesEnabled = nil
			case "exponent":
				v := 2
				m.FeeExponent = &v
			case "taker_only":
				m.FeeTakerOnly = nil
			case "version":
				m.ProtocolVersion = "v3"
			case "missing_hash":
				y.Hash = ""
			}
			r, e := Assess(m, y, n, q, now, time.Minute, 3*time.Second)
			if e != nil || r.EstimatedDifference != "" || r.ConservativeDifference != "" || r.TotalEstimate != "" || r.VerifiedArbitrage || r.Status == "positive_candidate_needs_review" {
				t.Fatal(r, e)
			}
		})
	}
}
func TestRejectsInvalidQuotesBoundsAndDecimalMetadata(t *testing.T) {
	m, y, n, now := fixture()
	for _, raw := range []string{`null`, `"NaN"`, `"1e-2"`, `-1`, `"1/2"`, `".1"`, `"1."`, `"010"`, `true`} {
		m.FeeRate = json.RawMessage(raw)
		r, e := Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
		if e != nil || r.Status != "fees_unknown" {
			t.Fatal(raw, r, e)
		}
	}
	y.Asks[0].Price = 0
	if _, e := Assess(m, y, n, 100, now, time.Minute, 3*time.Second); e == nil {
		t.Fatal("zero price accepted")
	}
	if _, e := Assess(m, y, n, 1000001, now, time.Minute, 3*time.Second); e == nil {
		t.Fatal("quantity bound ignored")
	}
}
func TestExceptionFlagsDoNotVerifySettlement(t *testing.T) {
	m, y, n, now := fixture()
	m.Description = "If canceled, resolve at last fair market price; otherwise possibly 50-50."
	r, e := Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || len(r.RuleFlags) < 3 || r.VerifiedArbitrage || !strings.Contains(r.Reason, "exceptional settlement are unverified") {
		t.Fatal(r, e)
	}
	m.ProtocolVersion = "v2"
	m.ConditionID = "0x01" + strings.Repeat("a", 60)
	y.ConditionID = m.ConditionID
	n.ConditionID = m.ConditionID
	c, _ := new(big.Int).SetString(m.ConditionID[2:], 16)
	c.Lsh(c, 8)
	y.AssetID = c.String()
	n.AssetID = new(big.Int).Add(c, big.NewInt(1)).String()
	m.Outcomes = []models.Outcome{{Name: "Yes", TokenID: y.AssetID}, {Name: "No", TokenID: n.AssetID}}
	r, e = Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.Status != "positive_candidate_needs_review" {
		t.Fatal(r, e)
	}
}

func TestMatchedNegativeRiskMetadataRemainsConditional(t *testing.T) {
	m, y, n, now := fixture()
	m.NegativeRisk = boolp(true)
	y.NegativeRisk = true
	n.NegativeRisk = true
	r, e := Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.Status != "positive_candidate_needs_review" || r.VerifiedArbitrage {
		t.Fatal(r, e)
	}
}

func TestDocumentedCollateralFeeModelDoesNotUseLegacyTokenHaircut(t *testing.T) {
	m, y, n, now := fixture()
	y.Asks[0].Price = 1000
	n.Asks[0].Price = 8950
	n.TickSize = 10
	r, e := Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.EstimatedDifference != "0.316020" || r.ConservativeDifference != "-0.400000" || r.Status != "positive_candidate_needs_review" || r.PricingBasis != "documented_collateral_fee_model_v2" || r.VerifiedArbitrage {
		t.Fatal(r, e)
	}
	m.ProtocolVersion = "v2"
	m.ConditionID = "0x01" + strings.Repeat("a", 60)
	y.ConditionID = m.ConditionID
	n.ConditionID = m.ConditionID
	c, _ := new(big.Int).SetString(m.ConditionID[2:], 16)
	c.Lsh(c, 8)
	y.AssetID = c.String()
	n.AssetID = new(big.Int).Add(c, big.NewInt(1)).String()
	m.Outcomes = []models.Outcome{{Name: "Yes", TokenID: y.AssetID}, {Name: "No", TokenID: n.AssetID}}
	r, e = Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.EstimatedDifference != "0.316020" {
		t.Fatal(r, e)
	}
}

func TestV2PaddedConditionAndPositionIdentity(t *testing.T) {
	m, y, n, now := fixture()
	m.ProtocolVersion = "v2"
	m.ConditionID = "0x028fa94568f206cde2990efc420434c8e9000b00000000000000000000000000"
	c, _ := new(big.Int).SetString(m.ConditionID[2:], 16)
	y.AssetID = c.String()
	n.AssetID = new(big.Int).Add(c, big.NewInt(1)).String()
	m.Outcomes = []models.Outcome{{Name: "Yes", TokenID: y.AssetID}, {Name: "No", TokenID: n.AssetID}}
	y.ConditionID = m.ConditionID[:64]
	n.ConditionID = m.ConditionID
	r, e := Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.EstimatedDifference == "" {
		t.Fatal(r, e)
	}
	m.Outcomes[1].TokenID = "22"
	r, e = Assess(m, y, n, 100, now, time.Minute, 3*time.Second)
	if e != nil || r.Status != "unsupported_identity" || r.EstimatedDifference != "" {
		t.Fatal(r, e)
	}
	if validCondition(m.ConditionID[:64]+"02", "v2") {
		t.Fatal("invalid outcome byte accepted")
	}
}
