package polymarket

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

// ClarificationPage retains complete API records, including state and publication
// metadata. An empty successful page is not proof that no other channel has notices.
type ClarificationPage struct {
	Filter  string            `json:"filter"`
	ID      string            `json:"id"`
	Offset  int               `json:"offset"`
	Records []json.RawMessage `json:"records"`
	HasMore bool              `json:"has_more_possible"`
}

var decimalID = regexp.MustCompile(`^[0-9]{1,30}$`)
var questionID = regexp.MustCompile(`^0x[0-9a-fA-F]{64}$`)

func (c *Client) FetchClarifications(ctx context.Context, filter, id string, limit, offset int) (ClarificationPage, error) {
	result := ClarificationPage{Filter: filter, ID: id, Offset: offset, Records: []json.RawMessage{}}
	valid := (filter == "market_id" || filter == "event_id") && decimalID.MatchString(id) || filter == "question_id" && questionID.MatchString(id)
	if !valid || limit < 1 || limit > 100 || offset < 0 {
		return result, fmt.Errorf("invalid clarification filter, ID or pagination")
	}
	q := url.Values{filter: {id}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}, "order": {"id"}, "ascending": {"true"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/market-clarifications?"+q.Encode(), nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return result, fmt.Errorf("clarifications: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, fmt.Errorf("clarifications HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return result, err
	}
	if len(body) > maxResponseBytes {
		return result, fmt.Errorf("clarification response exceeds 4 MiB")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		return result, fmt.Errorf("clarifications must be an array")
	}
	var records []json.RawMessage
	if err := json.Unmarshal(body, &records); err != nil {
		return result, err
	}
	if len(records) > limit {
		return result, fmt.Errorf("clarification page exceeds requested limit")
	}
	field := map[string]string{"market_id": "marketId", "event_id": "eventId", "question_id": "questionId"}[filter]
	for _, raw := range records {
		var record map[string]json.RawMessage
		if err := json.Unmarshal(raw, &record); err != nil {
			return result, err
		}
		var content string
		if err := json.Unmarshal(record["content"], &content); err != nil || content == "" {
			return result, fmt.Errorf("clarification lacks content")
		}
		var identity any
		if err := json.Unmarshal(record[field], &identity); err != nil {
			return result, fmt.Errorf("clarification lacks filter identity")
		}
		actual := string(record[field])
		if len(actual) > 0 && actual[0] == '"' {
			if err := json.Unmarshal(record[field], &actual); err != nil {
				return result, err
			}
		}
		if actual != id {
			return result, fmt.Errorf("clarification identity mismatch")
		}
		if len(record["id"]) == 0 || bytes.Equal(record["id"], []byte("null")) {
			return result, fmt.Errorf("clarification lacks ID")
		}
		// Canonicalize object keys/whitespace while preserving numeric precision.
		var value any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return result, err
		}
		canonical, err := json.Marshal(value)
		if err != nil {
			return result, err
		}
		result.Records = append(result.Records, canonical)
	}
	result.HasMore = len(records) == limit
	return result, nil
}
