package cronometer_test

import (
	"errors"
	"testing"

	"github.com/duncanite/mcp-cronometer/cronometer"
)

// TestParseDay: a day is ten characters, 2006-01-02, and a date the
// calendar has; each edge, one step past it and a member between.
func TestParseDay(t *testing.T) {
	t.Parallel()

	for text, valid := range map[string]bool{
		"2026-03-07": true, "2024-02-29": true, "0001-01-01": true, "9999-12-31": true, "2026-12-01": true,
		"2026-02-29": false, "2026-13-01": false, "2026-00-10": false, "2026-01-32": false, "2026-01-00": false,
		"2026-3-7": false, "26-03-07": false, "2026-03-07 ": false, " 2026-03-07": false, "": false,
		"2026-03-07T00:00:00Z": false, "today": false, "2026/03/07": false, "10000-01-01": false,
	} {
		parsed, err := cronometer.ParseDay(text)

		switch {
		case valid && (err != nil || parsed.String() != text || parsed.IsZero()):
			t.Errorf("%q: %v, %v", text, parsed, err)
		case !valid && (!errors.Is(err, cronometer.ErrArgument) || !parsed.IsZero()):
			t.Errorf("%q: %v, %v", text, parsed, err)
		}
	}

	if !(cronometer.Day{}).IsZero() {
		t.Error("the zero Day is a day")
	}
}

// TestParseClock: a time is 15:04 or 15:04:05, on a clock of twenty-four
// hours.
func TestParseClock(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"00:00": "00:00:00", "23:59": "23:59:00", "08:05": "08:05:00", "08:05:09": "08:05:09",
		"23:59:59": "23:59:59", "00:00:00": "00:00:00",
		"24:00": "", "23:60": "", "23:59:60": "", "8:05": "", "08:5": "", "08:05:9": "", "0805": "",
		"08:05 ": "", //nolint:gocritic // mapKey: the space after it is the case
		"":       "", "08:05:09.5": "", "08:05PM": "", "-1:00": "",
	} {
		parsed, err := cronometer.ParseClock(text)

		switch {
		case want != "" && (err != nil || parsed.String() != want):
			t.Errorf("%q: %v, %v", text, parsed, err)
		case want == "" && (!errors.Is(err, cronometer.ErrArgument) || parsed != cronometer.Clock{}):
			t.Errorf("%q: %v, %v", text, parsed, err)
		}
	}
}

// TestDayAdd: the day so many days after, or before, across the end of a
// month, of a year, and the twenty-ninth of February.
func TestDayAdd(t *testing.T) {
	t.Parallel()

	for _, step := range []struct {
		from string
		days int
		want string
	}{
		{"2026-03-07", 0, "2026-03-07"},
		{"2026-03-07", -1, "2026-03-06"},
		{"2026-03-01", -1, "2026-02-28"},
		{"2024-03-01", -1, "2024-02-29"},
		{"2026-01-01", -1, "2025-12-31"},
		{"2026-12-31", 1, "2027-01-01"},
		{"2026-03-07", 30, "2026-04-06"},
		{"2026-03-07", -366, "2025-03-06"},
	} {
		from, err := cronometer.ParseDay(step.from)
		if err != nil {
			t.Fatal(err)
		}

		if got := from.Add(step.days).String(); got != step.want {
			t.Errorf("%s and %d days: %s, want %s", step.from, step.days, got, step.want)
		}
	}
}
