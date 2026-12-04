package completeset

import (
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
	"testing"
)

func TestSizeSelectionHonorsBothLegsAndRoundsUp(t *testing.T) {
	m, y, n, now := fixture()
	y.Asks[0].Price = 150
	y.TickSize = 10
	y.Asks[0].Size = 1000000000
	n.Asks[0].Size = 1000000000
	s := SelectQuantity(m, y, n, 10000)
	if s.Selected != 334 || s.Required != 334 || s.Status != "selected" {
		t.Fatal(s)
	}
	r, e := Assess(m, y, n, s.Selected, now, 60000000000, 3000000000)
	if e != nil || r.ConservativeDifference == "" {
		t.Fatal(r, e)
	}
	y.MinOrderSize = models.Shares(334000001)
	s = SelectQuantity(m, y, n, 10000)
	if s.Selected != 335 {
		t.Fatal(s)
	}
	n.MinOrderSize = models.Shares(400000001)
	s = SelectQuantity(m, y, n, 10000)
	if s.Selected != 401 {
		t.Fatal(s)
	}
}
func TestSizeSelectionDoesNotInventFeasibleLiquidityOrMinimums(t *testing.T) {
	for _, kind := range []string{"capacity", "cap", "missing_minimum", "empty_ask", "zero_price", "fractional_capacity", "off_tick"} {
		t.Run(kind, func(t *testing.T) {
			m, y, n, _ := fixture()
			cap := int64(10000)
			switch kind {
			case "capacity":
				n.Asks[0].Size = 1000000
			case "cap":
				cap = 1
			case "missing_minimum":
				m.OrderMinNotional = nil
			case "empty_ask":
				y.Asks = nil
			case "zero_price":
				y.Asks[0].Price = 0
			case "off_tick":
				y.Asks[0].Price = 4050
			case "fractional_capacity":
				n.Asks[0].Size = 12999999
			}
			s := SelectQuantity(m, y, n, cap)
			if s.Selected != 0 || s.Status == "selected" {
				t.Fatal(s)
			}
		})
	}
}
