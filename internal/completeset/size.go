package completeset

import (
	"fmt"
	"math"
	"math/big"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

type Sizing struct {
	DepthLevels    int    `json:"maximum_ask_levels_per_side,omitempty"`
	DepthAvailable int64  `json:"whole_pairs_within_depth,omitempty"`
	Status         string `json:"status"`
	Required       int64  `json:"minimum_whole_shares_per_side"`
	Available      int64  `json:"whole_pairs_at_top"`
	Cap            int64  `json:"configured_share_cap"`
	Selected       int64  `json:"selected_gross_shares_per_side"`
	Reason         string `json:"reason"`
}

// SelectQuantity picks the smallest gross whole-share amount satisfying both
// size interpretations on both legs. It neither consumes depth nor relaxes the
// fee, identity, freshness or complete-set checks in Assess.
func SelectQuantity(m models.Market, y, n models.TokenBook, cap int64) Sizing {
	r := Sizing{Status: "no_feasible_size", Cap: cap}
	if cap < 1 || cap > 1000000 {
		r.Status = "invalid_size_cap"
		r.Reason = "Share cap must be 1..1000000"
		return r
	}
	min, e := decimal(m.OrderMinNotional)
	if e != nil || min.Sign() <= 0 {
		r.Status = "minimum_unknown"
		r.Reason = "Minimum notional missing or unsupported"
		return r
	}
	r.Required = 1
	r.Available = math.MaxInt64
	for _, b := range []models.TokenBook{y, n} {
		a := b.BestAsk()
		if a == nil || a.Price <= 0 || a.Price >= models.Dollar || a.Size <= 0 || b.MinOrderSize <= 0 || b.TickSize <= 0 || a.Price%b.TickSize != 0 {
			r.Status = "invalid_quote"
			r.Reason = "Two valid asks and minimum sizes required"
			return r
		}
		needed := ceil(new(big.Rat).Quo(min, big.NewRat(int64(a.Price), 10000)), 1).Num()
		if !needed.IsInt64() {
			r.Reason = "Minimum exceeds supported quantity range"
			return r
		}
		q := needed.Int64()
		if q > r.Required {
			r.Required = q
		}
		size := int64(b.MinOrderSize) / 1000000
		if int64(b.MinOrderSize)%1000000 != 0 {
			size++
		}
		if size > r.Required {
			r.Required = size
		}
		available := int64(a.Size) / 1000000
		if available < r.Available {
			r.Available = available
		}
	}
	if r.Required > r.Available || r.Required > cap {
		r.Reason = fmt.Sprintf("Need %d whole shares per side; top capacity %d; configured cap %d", r.Required, r.Available, cap)
		return r
	}
	r.Status = "selected"
	r.Selected = r.Required
	r.Reason = "Smallest gross whole-share size meeting both legs' minimum size and notional; fees and net inventory remain conditional"
	return r
}
