package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/completeset"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/models"
)

type snapshot struct {
	market         models.Market
	y, n           models.TokenBook
	status, reason string
	refreshes      int
	beforeRefresh  string
}

func selectedDepth(o options) int {
	if o.depthLevels == 0 {
		return 1
	} // Existing internal callers use zero-valued options.
	return o.depthLevels
}

func assessSnapshot(s snapshot, o options, now time.Time) (completeset.Result, error) {
	if s.status != "" {
		return completeset.Result{MarketID: s.market.ID, Question: s.market.Question, ConditionID: s.market.ConditionID, Version: s.market.ProtocolVersion, Rules: s.market.Description, Quantity: o.quantity, YesBook: s.y, NoBook: s.n, EvaluatedAt: now, Status: s.status, Reason: s.reason}, nil
	}
	r, e := completeset.AssessDepth(s.market, s.y, s.n, o.quantity, now, o.maxAge, o.maxSkew, selectedDepth(o))
	if !o.autoSize || s.status != "" || e != nil {
		return r, e
	}
	switch r.Status {
	case "below_minimum", "insufficient_top_liquidity", "insufficient_depth_liquidity", "fees_unknown", "non_positive_estimate", "positive_candidate_needs_review":
	default:
		return r, e
	}
	selected := completeset.SelectQuantity(s.market, s.y, s.n, o.maxAutoQuantity)
	if selectedDepth(o) > 1 {
		selected = completeset.SelectDepthQuantity(s.market, s.y, s.n, o.maxAutoQuantity, selectedDepth(o))
	}
	quantity := selected.Selected
	if quantity == 0 {
		quantity = o.maxAutoQuantity
	}
	r, e = completeset.AssessDepth(s.market, s.y, s.n, quantity, now, o.maxAge, o.maxSkew, selectedDepth(o))
	r.Sizing = &selected
	if selected.Selected == 0 && r.EstimatedDifference != "" {
		return completeset.Result{}, fmt.Errorf("size selector disagrees with quote constraints")
	}
	return r, e
}
func resumeOffset(path string) (int, error) {
	f, e := os.Open(path)
	if e != nil {
		return 0, e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, (32<<20)+1))
	if e != nil {
		return 0, e
	}
	if len(data) > 32<<20 {
		return 0, fmt.Errorf("resume report exceeds 32 MiB")
	}
	var r struct {
		Mode string `json:"mode"`
		Next *int   `json:"next_offset"`
	}
	if e = json.Unmarshal(data, &r); e != nil {
		return 0, e
	}
	if r.Mode != "read_only_same_condition_complete_set_cost_scan" || r.Next == nil || *r.Next < 0 || *r.Next > 1000000000 {
		return 0, fmt.Errorf("resume requires a complete-set catalog report with valid next_offset")
	}
	return *r.Next, nil
}
