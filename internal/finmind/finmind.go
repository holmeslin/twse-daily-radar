// Package finmind builds FinMind v4 data API requests and checks responses.
//
// FinMind is a registered deviation from the first-hand-data rule, used for
// history only. Its terms forbid redistributing raw responses, so they go to
// the private raw store and never into the public repo.
package finmind

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

const Base = "https://api.finmindtrade.com/api/v4/data"

// ErrRateLimit is FinMind's hourly quota reply (status 402).
var ErrRateLimit = errors.New("rate limit")

// URL builds a request URL with parameters in sorted order, so the same
// query always has the same URL (the manifest uses it to skip done work).
// The token goes in the Authorization header, never in the URL.
func URL(dataset, dataID, start, end string) string {
	q := url.Values{"dataset": {dataset}}
	for k, v := range map[string]string{"data_id": dataID, "start_date": start, "end_date": end} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return Base + "?" + q.Encode()
}

// Validate accepts only {"status":200,"data":[...]} and returns the row count.
// Rate-limit and error replies (402, 400, ...) also arrive as JSON objects.
func Validate(body []byte) (int, error) {
	var env struct {
		Status int               `json:"status"`
		Msg    string            `json:"msg"`
		Data   []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return 0, fmt.Errorf("not a FinMind envelope: %w", err)
	}
	if env.Status == 402 {
		return 0, fmt.Errorf("%w: %s", ErrRateLimit, env.Msg)
	}
	if env.Status != 200 || env.Data == nil {
		return 0, fmt.Errorf("status %d: %s", env.Status, env.Msg)
	}
	return len(env.Data), nil
}
