// Package completeset performs read-only, conditional order-book cost checks.
// It does not verify token balances, merge eligibility or executable arbitrage.
package completeset

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

type Result struct {
	BestAskStatus          string             `json:"same_snapshot_best_ask_status,omitempty"`
	BestAskQuantity        int64              `json:"same_snapshot_best_ask_quantity,omitempty"`
	BestAskDifference      string             `json:"same_snapshot_best_ask_difference,omitempty"`
	DepthLevels            int                `json:"maximum_ask_levels_per_side"`
	DepthAvailable         int64              `json:"whole_pairs_within_depth"`
	YesDepth               *LegCost           `json:"yes_depth_cost,omitempty"`
	NoDepth                *LegCost           `json:"no_depth_cost,omitempty"`
	PricingBasis           string             `json:"pricing_basis"`
	EstimatedDifference    string             `json:"documented_fee_benchmark_minus_cost,omitempty"`
	DifferencePerGrossPair string             `json:"estimated_difference_per_gross_pair,omitempty"`
	Sizing                 *Sizing            `json:"automatic_sizing,omitempty"`
	RefreshAttempts        int                `json:"refresh_attempts"`
	StatusBeforeRefresh    string             `json:"status_before_refresh,omitempty"`
	NegativeRisk           *bool              `json:"negative_risk"`
	MinimumNotional        json.RawMessage    `json:"gamma_minimum_notional"`
	FeeTakerOnly           *bool              `json:"fee_taker_only"`
	MarketID               string             `json:"market_id"`
	Question               string             `json:"question"`
	ConditionID            string             `json:"condition_id"`
	Version                string             `json:"protocol_version"`
	Rules                  string             `json:"rules"`
	Status                 string             `json:"status"`
	Reason                 string             `json:"reason"`
	Quantity               int64              `json:"gross_shares_per_side"`
	Available              int64              `json:"whole_pairs_at_top"`
	YesAsk                 *models.TokenLevel `json:"yes_ask,omitempty"`
	NoAsk                  *models.TokenLevel `json:"no_ask,omitempty"`
	YesBook                models.TokenBook   `json:"yes_book"`
	NoBook                 models.TokenBook   `json:"no_book"`
	EvaluatedAt            time.Time          `json:"evaluated_at"`
	Premium                string             `json:"gross_premium_collateral,omitempty"`
	FeeEstimate            string             `json:"fee_estimate_collateral,omitempty"`
	TotalEstimate          string             `json:"cash_fee_cost_estimate_collateral,omitempty"`
	ConditionalBenchmark   string             `json:"conditional_balanced_set_benchmark,omitempty"`
	CashFeeDifference      string             `json:"cash_fee_benchmark_minus_cost,omitempty"`
	ShareFeeDifference     string             `json:"share_fee_benchmark_minus_cost,omitempty"`
	ConservativeDifference string             `json:"lower_of_fee_treatment_differences,omitempty"`
	NetBalancedShares      string             `json:"share_fee_balanced_inventory_estimate,omitempty"`
	FeesEnabled            *bool              `json:"fees_enabled"`
	FeeRate                json.RawMessage    `json:"fee_rate"`
	FeeExponent            *int               `json:"fee_exponent"`
	RuleFlags              []string           `json:"exception_wording_flags"`
	VerifiedArbitrage      bool               `json:"verified_arbitrage"`
}

func decimal(raw json.RawMessage) (*big.Rat, error) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, `"`) {
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
	}
	if len(s) == 0 || len(s) > 40 {
		return nil, fmt.Errorf("missing/invalid decimal")
	}
	parts := strings.Split(s, ".")
	if len(parts) > 2 || parts[0] == "" || (len(parts) == 2 && parts[1] == "") {
		return nil, fmt.Errorf("invalid decimal")
	}
	if len(parts[0]) > 1 && parts[0][0] == '0' {
		return nil, fmt.Errorf("ambiguous leading zero in decimal")
	}
	for _, c := range s {
		if (c < '0' || c > '9') && c != '.' {
			return nil, fmt.Errorf("invalid decimal")
		}
	}
	v, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("invalid decimal")
	}
	return v, nil
}
func feeRate(m models.Market) (*big.Rat, error) {
	if m.FeesEnabled == nil {
		return nil, fmt.Errorf("feesEnabled missing")
	}
	if !*m.FeesEnabled {
		return new(big.Rat), nil
	}
	if m.FeeExponent == nil || *m.FeeExponent != 1 || m.FeeTakerOnly == nil || !*m.FeeTakerOnly {
		return nil, fmt.Errorf("requires exponent=1 and takerOnly=true")
	}
	r, e := decimal(m.FeeRate)
	if e != nil || r.Cmp(big.NewRat(1, 1)) > 0 {
		return nil, fmt.Errorf("fee rate missing or unsupported")
	}
	return r, nil
}
func ceil(v *big.Rat, scale int64) *big.Rat {
	x := new(big.Rat).Mul(v, big.NewRat(scale, 1))
	n := new(big.Int).Quo(x.Num(), x.Denom())
	if new(big.Int).Mod(x.Num(), x.Denom()).Sign() != 0 {
		n.Add(n, big.NewInt(1))
	}
	return new(big.Rat).SetFrac(n, big.NewInt(scale))
}

// canonicalCondition mirrors the SDK's bytes31 V2 Router representation.
// Gamma/CLOB may publish the V2 ID with a final binary outcome byte. Only
// BinaryModule/NegRiskModule conditions and their verified position pair pass.
func canonicalCondition(id, version string) (string, bool) {
	if !strings.HasPrefix(id, "0x") {
		return "", false
	}
	b, e := hex.DecodeString(id[2:])
	if e != nil {
		return "", false
	}
	if version == "v1" && len(b) == 32 {
		return strings.ToLower(id), true
	}
	if version == "v2" {
		if len(b) == 32 && (b[31] == 0 || b[31] == 1) {
			b = b[:31]
		}
		if len(b) == 31 && (b[0] == 1 || b[0] == 2) {
			return "0x" + hex.EncodeToString(b), true
		}
	}
	return "", false
}
func validCondition(id, version string) bool { _, ok := canonicalCondition(id, version); return ok }
func sameCondition(a, b, version string) bool {
	x, ok := canonicalCondition(a, version)
	y, yok := canonicalCondition(b, version)
	return ok && yok && x == y
}
func validV2Pair(condition, yes, no string) bool {
	canonical, ok := canonicalCondition(condition, "v2")
	if !ok {
		return false
	}
	for _, id := range []string{yes, no} {
		if len(id) == 0 || len(id) > 78 {
			return false
		}
		for _, ch := range id {
			if ch < '0' || ch > '9' {
				return false
			}
		}
	}
	c, ok := new(big.Int).SetString(canonical[2:], 16)
	if !ok {
		return false
	}
	c.Lsh(c, 8)
	a, aok := new(big.Int).SetString(yes, 10)
	b, bok := new(big.Int).SetString(no, 10)
	if !aok || !bok {
		return false
	}
	other := new(big.Int).Add(c, big.NewInt(1))
	return (a.Cmp(c) == 0 && b.Cmp(other) == 0) || (b.Cmp(c) == 0 && a.Cmp(other) == 0)
}

// Assess assumes the gross quantity fills at each best ask. Current official
// sources support collateral fees; legacy token-fee calculations are stress
// comparisons only. Neither verifies actual balances or merge eligibility.
func Assess(m models.Market, y, n models.TokenBook, q int64, now time.Time, maxAge, maxSkew time.Duration) (Result, error) {
	return AssessDepth(m, y, n, q, now, maxAge, maxSkew, 1)
}

// AssessDepth walks at most levels sorted asks per side, retaining the same
// identity, freshness and minimum gates as the best-ask assessment.
func AssessDepth(m models.Market, y, n models.TokenBook, q int64, now time.Time, maxAge, maxSkew time.Duration, levels int) (Result, error) {
	r := Result{DepthLevels: levels, PricingBasis: "documented_collateral_fee_model_v2", NegativeRisk: m.NegativeRisk, MinimumNotional: m.OrderMinNotional, FeeTakerOnly: m.FeeTakerOnly, MarketID: m.ID, Question: m.Question, ConditionID: m.ConditionID, Version: m.ProtocolVersion, Rules: m.Description, Status: "unavailable", Quantity: q, YesBook: y, NoBook: n, EvaluatedAt: now, FeesEnabled: m.FeesEnabled, FeeRate: m.FeeRate, FeeExponent: m.FeeExponent, RuleFlags: []string{}}
	if levels < 1 || levels > 1000 || q < 1 || q > 1000000 || now.IsZero() || maxAge <= 0 || maxSkew <= 0 {
		return r, fmt.Errorf("invalid quantity or freshness bounds")
	}
	for _, word := range []string{"50-50", "50/50", "fair price", "fair market price", "cancel", "void", "refund", "abandon", "postpon"} {
		if strings.Contains(strings.ToLower(m.Description), word) {
			r.RuleFlags = append(r.RuleFlags, word)
		}
	}
	if status, reason := ValidateMarket(m); status != "" {
		r.Status, r.Reason = status, reason
		return r, nil
	}
	yes, no, _ := m.YesNoOutcomes()
	if y.NegativeRisk != *m.NegativeRisk || n.NegativeRisk != *m.NegativeRisk {
		r.Status = "negative_risk_mismatch"
		r.Reason = "Gamma and outcome books disagree about negative-risk metadata"
		return r, nil
	}

	if y.AssetID != yes.TokenID || n.AssetID != no.TokenID || !sameCondition(y.ConditionID, m.ConditionID, m.ProtocolVersion) || !sameCondition(n.ConditionID, m.ConditionID, m.ProtocolVersion) {
		r.Status = "identity_mismatch"
		r.Reason = "Books do not match both assets of the same condition"
		return r, nil
	}
	for _, b := range []models.TokenBook{y, n} {
		if b.Timestamp.IsZero() || b.ReceivedAt.IsZero() || b.Hash == "" || now.Sub(b.Timestamp) > maxAge || now.Sub(b.ReceivedAt) > maxAge || b.Timestamp.After(now.Add(5*time.Second)) || b.ReceivedAt.After(now.Add(5*time.Second)) || b.Timestamp.After(b.ReceivedAt.Add(5*time.Second)) {
			r.Status = "stale_or_invalid_snapshot"
			r.Reason = "Snapshot/receipt timestamps are stale, missing or implausibly in the future"
			return r, nil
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
		return r, nil
	}
	r.YesAsk, r.NoAsk = y.BestAsk(), n.BestAsk()
	if r.YesAsk == nil || r.NoAsk == nil {
		r.Status = "missing_ask"
		r.Reason = "Both actual best asks are required; no price complements inferred"
		return r, nil
	}
	a, b := r.YesAsk, r.NoAsk
	for _, side := range []struct {
		l    *models.TokenLevel
		book models.TokenBook
	}{{a, y}, {b, n}} {
		if side.l.Price <= 0 || side.l.Price >= models.Dollar || side.l.Size <= 0 || side.book.TickSize <= 0 || side.book.MinOrderSize <= 0 || side.l.Price%side.book.TickSize != 0 {
			return r, fmt.Errorf("invalid ask or trading constraint")
		}
	}
	r.Available = int64(a.Size) / 1000000
	if v := int64(b.Size) / 1000000; v < r.Available {
		r.Available = v
	}
	yc, err := walkAsks(y, q, levels, new(big.Rat))
	if err != nil {
		return r, err
	}
	nc, err := walkAsks(n, q, levels, new(big.Rat))
	if err != nil {
		return r, err
	}
	r.DepthAvailable = yc.available
	if nc.available < r.DepthAvailable {
		r.DepthAvailable = nc.available
	}
	if !yc.complete || !nc.complete {
		r.Status, r.Reason = "insufficient_depth_liquidity", "Requested size exceeds available asks within the configured depth bound; no partial cost comparison"
		if levels == 1 {
			r.Status, r.Reason = "insufficient_top_liquidity", "Requested gross size exceeds top-of-book capacity; deeper levels are not consumed"
		}
		return r, nil
	}
	if q*1000000 < int64(y.MinOrderSize) || q*1000000 < int64(n.MinOrderSize) {
		r.Status = "below_minimum"
		r.Reason = "Requested size below a CLOB minimum-size field"
		return r, nil
	}
	minNotional, e := decimal(m.OrderMinNotional)
	if e != nil || minNotional.Sign() <= 0 {
		r.Status = "minimum_unknown"
		r.Reason = "Gamma minimum order notional missing or unsupported"
		return r, nil
	}
	yp, np := yc.premium, nc.premium
	if yp.Cmp(minNotional) < 0 || np.Cmp(minNotional) < 0 {
		r.Status = "below_minimum"
		r.Reason = "Each leg must also meet Gamma's documented minimum collateral notional; both interpretations of minimum-size fields are enforced conservatively"
		return r, nil
	}
	premium := new(big.Rat).Add(yp, np)
	r.Premium = premium.FloatString(5)
	rate, e := feeRate(m)
	if e != nil {
		r.Status = "fees_unknown"
		r.Reason = e.Error() + "; fee-adjusted comparison withheld"
		return r, nil
	}
	yc, _ = walkAsks(y, q, levels, rate)
	nc, _ = walkAsks(n, q, levels, rate)
	r.YesDepth, r.NoDepth = &yc.detail, &nc.detail
	yf, nf := yc.fees, nc.fees
	fees := new(big.Rat).Add(yf, nf)
	total := new(big.Rat).Add(premium, fees)
	benchmark := big.NewRat(q, 1)
	cashDifference := new(big.Rat).Sub(benchmark, total)
	// If buy fees are withheld as outcome units, round the estimated deduction up
	// to a millionth and only benchmark the smaller remaining YES/NO balance.
	ydeduct, ndeduct := yc.deduction, nc.deduction
	net := new(big.Rat).Sub(benchmark, ydeduct)
	other := new(big.Rat).Sub(benchmark, ndeduct)
	if other.Cmp(net) < 0 {
		net = other
	}
	if net.Sign() < 0 {
		r.Status = "unsupported_fee_inventory"
		r.Reason = "Estimated token fee exceeds bought size; comparison withheld"
		return r, nil
	}
	shareDifference := new(big.Rat).Sub(net, premium)
	lower := cashDifference
	if shareDifference.Cmp(lower) < 0 {
		lower = shareDifference
	}
	r.FeeEstimate, r.TotalEstimate = fees.FloatString(5), total.FloatString(5)
	r.ConditionalBenchmark, r.NetBalancedShares = benchmark.FloatString(6), net.FloatString(6)
	r.CashFeeDifference, r.ShareFeeDifference, r.ConservativeDifference = cashDifference.FloatString(6), shareDifference.FloatString(6), lower.FloatString(6)
	r.Status = "non_positive_estimate"
	r.EstimatedDifference = cashDifference.FloatString(6)
	if cashDifference.Sign() > 0 {
		r.Status = "positive_candidate_needs_review"
	}
	r.Reason = "Primary estimate uses collateral fees supported by current official exchange source and SDK. Legacy token-fee values are a stress comparison, not the current pricing basis. Conditional complete-set benchmark only. Net balances, merge path and exceptional settlement are unverified; separate asks are not an atomic package. Fees rounded upward per consumed price level; actual fill-level rounding can differ."
	return r, nil
}

// ValidateMarket checks metadata before any order-book requests.
func ValidateMarket(m models.Market) (string, string) {
	yes, no, binary := m.YesNoOutcomes()
	if !binary || yes.TokenID == "" || no.TokenID == "" || yes.TokenID == no.TokenID || !validCondition(m.ConditionID, m.ProtocolVersion) {
		return "unsupported_identity", "Requires recognized protocol, valid condition ID and distinct literal YES/NO assets"
	}
	if m.ProtocolVersion == "v2" && !validV2Pair(m.ConditionID, yes.TokenID, no.TokenID) {
		return "unsupported_identity", "V2 positions do not form the two outcomes of the declared condition"
	}
	if m.AcceptingOrders == nil || !*m.AcceptingOrders || m.OrderBookEnabled == nil || !*m.OrderBookEnabled || m.Archived == nil || *m.Archived {
		return "market_not_ready", "Order acceptance, enabled book or non-archived state is missing/false"
	}
	if m.NegativeRisk == nil {
		return "negative_risk_unknown", "Negative-risk metadata is required to identify the applicable position route"
	}
	return "", ""
}
