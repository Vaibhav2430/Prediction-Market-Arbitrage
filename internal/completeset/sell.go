package completeset

import (
	"encoding/json"
	"fmt"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"math/big"
	"time"
)

type SellFill struct {
	Price         models.Price  `json:"price"`
	Shares        models.Shares `json:"shares"`
	GrossProceeds string        `json:"gross_proceeds_collateral"`
	Fee           string        `json:"estimated_fee_collateral"`
}
type SellLeg struct {
	Fills           []SellFill `json:"hypothetical_fills"`
	WeightedAverage string     `json:"weighted_average_price"`
	GrossProceeds   string     `json:"gross_proceeds_collateral"`
	Fees            string     `json:"estimated_fees_collateral"`
}
type SellSizing struct {
	Status    string `json:"status"`
	Required  int64  `json:"minimum_whole_shares_per_side"`
	Available int64  `json:"whole_pairs_within_bid_depth"`
	Cap       int64  `json:"configured_share_cap"`
	Selected  int64  `json:"selected_shares_per_side"`
	Reason    string `json:"reason"`
}
type SellResult struct {
	MarketID          string           `json:"market_id"`
	Question          string           `json:"question"`
	ConditionID       string           `json:"condition_id"`
	Version           string           `json:"protocol_version"`
	Rules             string           `json:"rules"`
	Status            string           `json:"status"`
	Reason            string           `json:"reason"`
	Quantity          int64            `json:"required_balanced_inventory_per_side"`
	Available         int64            `json:"whole_pairs_within_bid_depth"`
	DepthLevels       int              `json:"maximum_bid_levels_per_side"`
	YesBook           models.TokenBook `json:"yes_book"`
	NoBook            models.TokenBook `json:"no_book"`
	YesDepth          *SellLeg         `json:"yes_bid_depth,omitempty"`
	NoDepth           *SellLeg         `json:"no_bid_depth,omitempty"`
	EvaluatedAt       time.Time        `json:"evaluated_at"`
	GrossProceeds     string           `json:"gross_proceeds_collateral,omitempty"`
	Fees              string           `json:"estimated_fees_collateral,omitempty"`
	NetProceeds       string           `json:"net_proceeds_collateral,omitempty"`
	Benchmark         string           `json:"nominal_complete_set_benchmark,omitempty"`
	Difference        string           `json:"net_proceeds_minus_benchmark,omitempty"`
	DifferencePerPair string           `json:"difference_per_pair,omitempty"`
	InventoryStatus   string           `json:"inventory_status"`
	Sizing            *SellSizing      `json:"automatic_sizing,omitempty"`
	FeesEnabled       *bool            `json:"fees_enabled"`
	FeeRate           json.RawMessage  `json:"fee_rate"`
	FeeExponent       *int             `json:"fee_exponent"`
	FeeTakerOnly      *bool            `json:"fee_taker_only"`
	MinimumNotional   json.RawMessage  `json:"gamma_minimum_notional"`
	NegativeRisk      *bool            `json:"negative_risk"`
	RuleFlags         []string         `json:"exception_wording_flags"`
	VerifiedArbitrage bool             `json:"verified_arbitrage"`
}

func sellLeg(w walkCost) *SellLeg {
	r := &SellLeg{WeightedAverage: w.detail.WeightedAverage, GrossProceeds: w.detail.Premium, Fees: w.detail.Fees}
	for _, fill := range w.detail.Fills {
		r.Fills = append(r.Fills, SellFill{fill.Price, fill.Shares, fill.Premium, fill.Fee})
	}
	return r
}

// SelectSellQuantity applies both size and conservative notional gates to bids.
// It sizes a hypothetical sale, not available balances or an executable split.
func SelectSellQuantity(m models.Market, y, n models.TokenBook, cap int64, levels int) SellSizing {
	s := selectDepthQuantity(m, y, n, cap, levels, true)
	return SellSizing{s.Status, s.Required, s.DepthAvailable, s.Cap, s.Selected, s.Reason}
}

func AssessSell(m models.Market, y, n models.TokenBook, q int64, now time.Time, maxAge, maxSkew time.Duration, levels int) (SellResult, error) {
	base, valid, err := snapshotAssessment(m, y, n, q, now, maxAge, maxSkew, levels)
	r := SellResult{MarketID: m.ID, Question: m.Question, ConditionID: m.ConditionID, Version: m.ProtocolVersion, Rules: m.Description,
		Status: base.Status, Reason: base.Reason, Quantity: q, DepthLevels: levels, YesBook: y, NoBook: n, EvaluatedAt: now,
		InventoryStatus: "unverified: balances, approvals and split route not checked", FeesEnabled: m.FeesEnabled, FeeRate: m.FeeRate,
		FeeExponent: m.FeeExponent, FeeTakerOnly: m.FeeTakerOnly, MinimumNotional: m.OrderMinNotional, NegativeRisk: m.NegativeRisk, RuleFlags: base.RuleFlags}
	if err != nil || !valid {
		return r, err
	}
	if y.BestBid() == nil || n.BestBid() == nil {
		r.Status, r.Reason = "missing_bid", "Both actual bid books are required; no complements or indicative prices inferred"
		return r, nil
	}
	yc, err := walkBids(y, q, levels, new(big.Rat))
	if err != nil {
		return r, err
	}
	nc, err := walkBids(n, q, levels, new(big.Rat))
	if err != nil {
		return r, err
	}
	r.Available = yc.available
	if nc.available < r.Available {
		r.Available = nc.available
	}
	if !yc.complete || !nc.complete {
		r.Status, r.Reason = "insufficient_bid_liquidity", "Requested inventory exceeds bids within configured level bound; partial proceeds comparison withheld"
		return r, nil
	}
	if q*1000000 < int64(y.MinOrderSize) || q*1000000 < int64(n.MinOrderSize) {
		r.Status, r.Reason = "below_minimum", "Requested sale below a CLOB minimum share size"
		return r, nil
	}
	minimum, e := decimal(m.OrderMinNotional)
	if e != nil || minimum.Sign() <= 0 {
		r.Status, r.Reason = "minimum_unknown", "Gamma minimum notional missing or unsupported"
		return r, nil
	}
	if yc.premium.Cmp(minimum) < 0 || nc.premium.Cmp(minimum) < 0 {
		r.Status, r.Reason = "below_minimum", "Each leg must conservatively meet Gamma minimum collateral notional using its bid proceeds"
		return r, nil
	}
	rate, e := feeRate(m)
	if e != nil {
		r.Status, r.Reason = "fees_unknown", e.Error()+"; net proceeds withheld"
		return r, nil
	}
	yc, _ = walkBids(y, q, levels, rate)
	nc, _ = walkBids(n, q, levels, rate)
	// Validate fees independently per leg, as settlement cannot subsidize one
	// leg's fee from the other's proceeds.
	if yc.fees.Cmp(yc.premium) > 0 || nc.fees.Cmp(nc.premium) > 0 {
		r.Status, r.Reason = "unsupported_fee_proceeds", "Estimated fees exceed a leg's proceeds"
		return r, nil
	}
	gross := new(big.Rat).Add(yc.premium, nc.premium)
	fees := new(big.Rat).Add(yc.fees, nc.fees)
	net := new(big.Rat).Sub(gross, fees)
	benchmark := big.NewRat(q, 1)
	difference := new(big.Rat).Sub(net, benchmark)
	r.YesDepth, r.NoDepth = sellLeg(yc), sellLeg(nc)
	r.GrossProceeds, r.Fees, r.NetProceeds = gross.FloatString(10), fees.FloatString(5), net.FloatString(10)
	r.Benchmark, r.Difference = benchmark.FloatString(6), difference.FloatString(10)
	r.DifferencePerPair = new(big.Rat).Quo(difference, benchmark).FloatString(12)
	r.Status = "non_positive_estimate"
	if difference.Sign() > 0 {
		r.Status = "positive_candidate_needs_inventory_review"
	}
	r.Reason = "Conditional sale of balanced inventory only. Net proceeds deduct collateral fee estimates rounded up per consumed bid level; actual fill-level rounding may differ. The nominal collateral benchmark is not acquisition cost or verified profit. Inventory, split eligibility, approvals, costs and both fills remain unverified. No orders or position operations."
	return r, nil
}

func ValidateSellBounds(q int64, levels int) error {
	if q < 1 || q > 1000000 || levels < 1 || levels > 1000 {
		return fmt.Errorf("invalid quantity/depth bounds")
	}
	return nil
}
