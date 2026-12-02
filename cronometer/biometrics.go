package cronometer

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Unit is a unit a biometric is read in.
type Unit struct {
	ID   int64
	Name string
}

// Metric is something an account measures of its body: its weight, its
// body fat.
type Metric struct {
	ID   int64
	Name string
	// Units is the units a reading of it may be in.
	Units []Unit
}

// Reading is what a metric read on a day. Cronometer gives one a day: the
// average, of a day that has several.
type Reading struct {
	Day   Day
	Value float64
}

// Biometric is a reading to record.
type Biometric struct {
	Day Day
	// MetricID is one of Metrics, and UnitID one of its units.
	MetricID int64
	UnitID   int64
	Value    float64
}

// unitAnswer is a unit on the wire.
type unitAnswer struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// metricAnswer is a metric on the wire.
type metricAnswer struct {
	ID    int64        `json:"id"`
	Name  string       `json:"name"`
	Units []unitAnswer `json:"units"`
}

// readingAnswer is a reading on the wire.
type readingAnswer struct {
	Day   string   `json:"day"`
	Value *float64 `json:"value"`
}

// Metrics is everything an account can measure, read once for the Client.
func (c *Client) Metrics(ctx context.Context) ([]Metric, error) {
	held := c.held()

	held.mu.Lock()
	known := held.metrics
	held.mu.Unlock()

	if known == nil {
		var answer struct {
			Metrics []metricAnswer `json:"metrics"`
		}

		err := c.call(ctx, "/api/v2/get_metrics", firstRevision, nil, &answer)
		if err != nil {
			return nil, err
		}

		known = make([]Metric, 0, len(answer.Metrics))

		for _, given := range answer.Metrics {
			metric := Metric{ID: given.ID, Name: given.Name, Units: make([]Unit, 0, len(given.Units))}

			for _, unit := range given.Units {
				metric.Units = append(metric.Units, Unit(unit))
			}

			known = append(known, metric)
		}

		held.mu.Lock()
		held.metrics = known
		held.mu.Unlock()
	}

	// The caller's own, units and all.
	out := make([]Metric, 0, len(known))
	for _, metric := range known {
		metric.Units = slices.Clone(metric.Units)
		out = append(out, metric)
	}

	return out, nil
}

// nameBiometrics gives the biometrics among entries their metric's name
// and their unit's.
func (c *Client) nameBiometrics(ctx context.Context, entries []Entry) error {
	var metrics map[int64]Metric

	for i, entry := range entries {
		if entry.Kind != KindBiometric {
			continue
		}

		if metrics == nil {
			known, err := c.Metrics(ctx)
			if err != nil {
				return err
			}

			metrics = make(map[int64]Metric, len(known))
			for _, metric := range known {
				metrics[metric.ID] = metric
			}
		}

		metric := metrics[entry.MetricID]

		if entry.Name == "" {
			entries[i].Name = metric.Name
		}

		entries[i].Unit = metric.unit(entry.UnitID)
	}

	return nil
}

// unit is the name of the unit of that id among the metric's; empty when it
// has none.
func (m Metric) unit(id int64) string {
	for _, unit := range m.Units {
		if unit.ID == id {
			return unit.Name
		}
	}

	return ""
}

// Biometrics is a metric's readings from a day to another, both included,
// in that unit.
func (c *Client) Biometrics(ctx context.Context, metricID, unitID int64, from, until Day) ([]Reading, error) {
	switch {
	case from.IsZero() || until.IsZero():
		return nil, fmt.Errorf("%w: no day", ErrArgument)
	case until.before(from):
		return nil, fmt.Errorf("%w: %s is before %s", ErrArgument, until, from)
	}

	var answer struct {
		Data []readingAnswer `json:"data"`
	}

	err := c.call(ctx, "/api/v2/get_biometrics", firstRevision, map[string]any{
		"metricId": metricID,
		"unitId":   unitID,
		"start":    from.wire(),
		"end":      until.wire(),
	}, &answer)
	if err != nil {
		return nil, err
	}

	readings := make([]Reading, 0, len(answer.Data))

	for _, given := range answer.Data {
		day, isDay := readDay(given.Day)
		if !isDay {
			return nil, fmt.Errorf("%w: a reading of metric %d on %q, which is no day", ErrAnswer, metricID, given.Day)
		}

		// A reading with no value is none: nothing is read as a weight of
		// nothing.
		if given.Value == nil {
			return nil, fmt.Errorf("%w: a reading of metric %d on %s with no value", ErrAnswer, metricID, day)
		}

		readings = append(readings, Reading{Day: day, Value: *given.Value})
	}

	return readings, nil
}

// AddBiometric records a reading and returns its id. The metric and the
// unit are Cronometer's to refuse.
func (c *Client) AddBiometric(ctx context.Context, biometric Biometric) (string, error) {
	switch {
	case biometric.Day.IsZero():
		return "", fmt.Errorf("%w: no day", ErrArgument)
	case !countable(biometric.Value):
		return "", fmt.Errorf("%w: a reading of %v", ErrArgument, biometric.Value)
	}

	current, _, err := c.session(ctx, "")
	if err != nil {
		return "", err
	}

	var answer idAnswer

	err = c.call(ctx, "/api/v2/add_biometric", firstRevision, map[string]any{
		"biometric": map[string]any{
			"biometricId": 0,
			"type":        KindBiometric,
			"metricId":    biometric.MetricID,
			"unitId":      biometric.UnitID,
			"amount":      biometric.Value,
			"day":         biometric.Day.wire(),
			"order":       1,
			"meta":        nil,
			"externalId":  nil,
			"source":      nil,
			"userId":      current.user,
		},
	}, &answer)
	if err != nil {
		return "", err
	}

	if answer.ID.String() == "" {
		return "", fmt.Errorf("%w: no id for the reading added on %s", ErrAnswer, biometric.Day)
	}

	return answer.ID.String(), nil
}

// readDay reads a day as an answer writes it: with its zeros, 2026-01-02,
// or as a request does, without.
func readDay(text string) (Day, bool) {
	const parts = 3

	fields := strings.Split(text, "-")
	if len(fields) != parts {
		return Day{}, false
	}

	var numbers [parts]int

	for i, field := range fields {
		number, err := strconv.Atoi(field)
		if err != nil || number <= 0 {
			return Day{}, false
		}

		numbers[i] = number
	}

	day := Day{year: numbers[0], month: time.Month(numbers[1]), day: numbers[2]}

	// A day the calendar does not have is one time.Date moves to another.
	return day, dayOf(time.Date(day.year, day.month, day.day, 0, 0, 0, 0, time.UTC)) == day
}
