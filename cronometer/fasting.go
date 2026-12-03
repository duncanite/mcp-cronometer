package cronometer

import (
	"context"
	"encoding/json"
	"fmt"
)

// Fasts is the account's fasts from a day to another, both included, as
// Cronometer gives them: their shape is not known here.
func (c *Client) Fasts(ctx context.Context, from, until Day) (json.RawMessage, error) {
	switch {
	case from.IsZero() || until.IsZero():
		return nil, fmt.Errorf("%w: no day", ErrArgument)
	case until.before(from):
		return nil, fmt.Errorf("%w: %s is before %s", ErrArgument, until, from)
	}

	return c.raw(ctx, "/api/v2/get_fasting_with_date_range", map[string]any{
		"start": from.wire(),
		"end":   until.wire(),
	})
}

// FastingStats is what Cronometer sums the account's fasts up as, as it
// gives it: its shape is not known here.
func (c *Client) FastingStats(ctx context.Context) (json.RawMessage, error) {
	return c.raw(ctx, "/api/v2/get_fasting_stats", nil)
}
