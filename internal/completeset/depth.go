package completeset

import (
	"fmt"
	"math/big"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

// LevelCost represents a hypothetical fill, not an executed trade. Quantities
// retain the book's millionth-share precision, including partial final levels.
type LevelCost struct {
	Price   models.Price  `json:"price"`
	Shares  models.Shares `json:"shares"`
	Premium string        `json:"premium_collateral"`
	Fee     string        `json:"estimated_fee_collateral"`
}
type LegCost struct {
	Fills           []LevelCost `json:"hypothetical_fills"`
	WeightedAverage string      `json:"weighted_average_price"`
	Premium         string      `json:"premium_collateral"`
	Fees            string      `json:"estimated_fees_collateral"`
}
type walkCost struct {
	premium, fees, deduction *big.Rat
	available                int64
	complete                 bool
	detail                   LegCost
}

func walkAsks(book models.TokenBook, q int64, levels int, rate *big.Rat) (walkCost, error) {
	return walkBook(book, q, levels, rate, false)
}
func walkBids(book models.TokenBook, q int64, levels int, rate *big.Rat) (walkCost, error) {
	return walkBook(book, q, levels, rate, true)
}
func walkBook(book models.TokenBook, q int64, levels int, rate *big.Rat, sell bool) (walkCost, error) {
	r := walkCost{premium: new(big.Rat), fees: new(big.Rat), deduction: new(big.Rat)}
	if q < 1 || q > 1000000 || levels < 1 || levels > 1000 || book.TickSize <= 0 || book.MinOrderSize <= 0 {
		return r, fmt.Errorf("invalid depth constraints")
	}
	remaining := q * 1000000
	var previous models.Price
	// Capacity is capped at the maximum supported quantity, preventing overflow
	// even for unusually large API sizes. Validate all levels in the chosen bound.
	capacity := int64(0)
	quotes := book.Asks
	if sell {
		quotes = book.Bids
	}
	for i, level := range quotes {
		if i >= levels {
			break
		}
		if level.Price <= 0 || level.Price > models.Dollar || (!sell && i == 0 && level.Price == models.Dollar) || level.Size <= 0 || level.Price%book.TickSize != 0 || (i > 0 && ((!sell && level.Price <= previous) || (sell && level.Price >= previous))) {
			return r, fmt.Errorf("invalid, duplicate or unsorted quote within depth bound")
		}
		previous = level.Price
		add := int64(level.Size)
		if add > 1000000000000-capacity {
			add = 1000000000000 - capacity
		}
		capacity += add
		if remaining == 0 {
			continue
		}
		take := int64(level.Size)
		if take > remaining {
			take = remaining
		}
		shares := big.NewRat(take, 1000000)
		price := big.NewRat(int64(level.Price), 10000)
		premium := new(big.Rat).Mul(shares, price)
		fee := new(big.Rat).Mul(premium, new(big.Rat).Sub(big.NewRat(1, 1), price))
		fee.Mul(fee, rate)
		fee = ceil(fee, 100000)
		r.premium.Add(r.premium, premium)
		r.fees.Add(r.fees, fee)
		if !sell {
			r.deduction.Add(r.deduction, ceil(new(big.Rat).Quo(fee, price), 1000000))
		}
		r.detail.Fills = append(r.detail.Fills, LevelCost{level.Price, models.Shares(take), premium.FloatString(10), fee.FloatString(5)})
		remaining -= take
	}
	r.available, r.complete = capacity/1000000, remaining == 0
	if r.complete {
		r.detail.WeightedAverage = new(big.Rat).Quo(r.premium, big.NewRat(q, 1)).FloatString(10)
		r.detail.Premium, r.detail.Fees = r.premium.FloatString(10), r.fees.FloatString(5)
	}
	return r, nil
}

// SelectDepthQuantity searches monotonically increasing cumulative notional,
// choosing the smallest whole quantity satisfying both legs within a fixed cap.
func SelectDepthQuantity(m models.Market, y, n models.TokenBook, cap int64, levels int) Sizing {
	return selectDepthQuantity(m, y, n, cap, levels, false)
}
func bestQuote(book models.TokenBook, sell bool) *models.TokenLevel {
	if sell {
		return book.BestBid()
	}
	return book.BestAsk()
}
func selectDepthQuantity(m models.Market, y, n models.TokenBook, cap int64, levels int, sell bool) (r Sizing) {
	r = Sizing{Status: "no_feasible_size", Cap: cap, DepthLevels: levels}
	// Preserve the historical top-only field; report depth capacity separately.
	defer func() {
		r.DepthAvailable = r.Available
		r.Available = 0
		if bestQuote(y, sell) != nil && bestQuote(n, sell) != nil {
			r.Available = int64(bestQuote(y, sell).Size) / 1000000
			if other := int64(bestQuote(n, sell).Size) / 1000000; other < r.Available {
				r.Available = other
			}
		}
	}()
	if cap < 1 || cap > 1000000 || levels < 1 || levels > 1000 {
		r.Status, r.Reason = "invalid_size_cap", "Quantity/depth bound invalid"
		return r
	}
	minimum, err := decimal(m.OrderMinNotional)
	if err != nil || minimum.Sign() <= 0 {
		r.Status, r.Reason = "minimum_unknown", "Minimum notional missing or unsupported"
		return r
	}
	r.Required, r.Available = 1, 1000000
	for _, book := range []models.TokenBook{y, n} {
		capacity, err := walkBook(book, cap, levels, new(big.Rat), sell)
		if err != nil {
			r.Status, r.Reason = "invalid_quote", err.Error()
			return r
		}
		if capacity.available < r.Available {
			r.Available = capacity.available
		}
		hi := capacity.available
		if hi > cap {
			hi = cap
		}
		if hi < 1 {
			r.Reason = "No whole-share depth capacity within bound"
			return r
		}
		feasible := func(q int64) bool {
			cost, err := walkBook(book, q, levels, new(big.Rat), sell)
			return err == nil && cost.complete && q*1000000 >= int64(book.MinOrderSize) && cost.premium.Cmp(minimum) >= 0
		}
		if !feasible(hi) {
			r.Reason = "Minimum size/notional cannot be met within depth and share caps"
			return r
		}
		lo := int64(1)
		for lo < hi {
			mid := lo + (hi-lo)/2
			if feasible(mid) {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		if lo > r.Required {
			r.Required = lo
		}
	}
	if r.Required > r.Available || r.Required > cap {
		r.Reason = "Combined minima exceed depth capacity or share cap"
		return r
	}
	r.Status, r.Selected, r.Reason = "selected", r.Required, "Smallest whole-share size meeting cumulative notional and CLOB minimum sizes within bounded quotes"
	return r
}
