package completeset

import (
	"fmt"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"strings"
	"time"
)

// snapshotAssessment applies identical metadata, position identity, exchange
// timestamp, receipt and skew checks before either book side is evaluated.
func snapshotAssessment(m models.Market, y, n models.TokenBook, q int64, now time.Time, maxAge, maxSkew time.Duration, levels int) (Result, bool, error) {
	r := Result{DepthLevels: levels, PricingBasis: "documented_collateral_fee_model_v2", NegativeRisk: m.NegativeRisk, MinimumNotional: m.OrderMinNotional, FeeTakerOnly: m.FeeTakerOnly, MarketID: m.ID, Question: m.Question, ConditionID: m.ConditionID, Version: m.ProtocolVersion, Rules: m.Description, Status: "unavailable", Quantity: q, YesBook: y, NoBook: n, EvaluatedAt: now, FeesEnabled: m.FeesEnabled, FeeRate: m.FeeRate, FeeExponent: m.FeeExponent, RuleFlags: []string{}}
	if levels < 1 || levels > 1000 || q < 1 || q > 1000000 || now.IsZero() || maxAge <= 0 || maxSkew <= 0 {
		return r, false, fmt.Errorf("invalid quantity or freshness bounds")
	}
	for _, word := range []string{"50-50", "50/50", "fair price", "fair market price", "cancel", "void", "refund", "abandon", "postpon"} {
		if strings.Contains(strings.ToLower(m.Description), word) {
			r.RuleFlags = append(r.RuleFlags, word)
		}
	}
	if status, reason := ValidateMarket(m); status != "" {
		r.Status, r.Reason = status, reason
		return r, false, nil
	}
	yes, no, _ := m.YesNoOutcomes()
	if y.NegativeRisk != *m.NegativeRisk || n.NegativeRisk != *m.NegativeRisk {
		r.Status = "negative_risk_mismatch"
		r.Reason = "Gamma and outcome books disagree about negative-risk metadata"
		return r, false, nil
	}

	if y.AssetID != yes.TokenID || n.AssetID != no.TokenID || !sameCondition(y.ConditionID, m.ConditionID, m.ProtocolVersion) || !sameCondition(n.ConditionID, m.ConditionID, m.ProtocolVersion) {
		r.Status = "identity_mismatch"
		r.Reason = "Books do not match both assets of the same condition"
		return r, false, nil
	}
	for _, b := range []models.TokenBook{y, n} {
		if b.Timestamp.IsZero() || b.ReceivedAt.IsZero() || b.Hash == "" || now.Sub(b.Timestamp) > maxAge || now.Sub(b.ReceivedAt) > maxAge || b.Timestamp.After(now.Add(5*time.Second)) || b.ReceivedAt.After(now.Add(5*time.Second)) || b.Timestamp.After(b.ReceivedAt.Add(5*time.Second)) {
			r.Status = "stale_or_invalid_snapshot"
			r.Reason = "Snapshot/receipt timestamps are stale, missing or implausibly in the future"
			return r, false, nil
		}
	}
	skew := y.Timestamp.Sub(n.Timestamp)
	if skew < 0 {
		skew = -skew
	}
	receiptSkew := y.ReceivedAt.Sub(n.ReceivedAt)
	if receiptSkew < 0 {
		receiptSkew = -receiptSkew
	}
	if skew > maxSkew || receiptSkew > maxSkew {
		r.Status = "snapshot_skew"
		r.Reason = "YES/NO snapshots or local receipts are too far apart"
		return r, false, nil
	}
	return r, true, nil
}
