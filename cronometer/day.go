package cronometer

import (
	"context"
	"fmt"
	"time"
)

// Day is a day of the diary, a date with no time and no zone. The zero Day
// is no day: one comes from ParseDay, or from Now.
type Day struct {
	year  int
	month time.Month
	day   int
}

// ParseDay reads a day written as 2006-01-02.
func ParseDay(text string) (Day, error) {
	at, err := time.Parse(time.DateOnly, text)
	if err != nil {
		return Day{}, fmt.Errorf("%w: %q is not a day written as YYYY-MM-DD", ErrArgument, text)
	}

	return dayOf(at), nil
}

func dayOf(at time.Time) Day {
	year, month, day := at.Date()

	return Day{year: year, month: month, day: day}
}

// String writes the day as ParseDay reads it.
func (d Day) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.year, d.month, d.day) }

// Add is the day that many days after d, or before it when days is
// negative.
func (d Day) Add(days int) Day {
	return dayOf(time.Date(d.year, d.month, d.day+days, 0, 0, 0, 0, time.UTC))
}

// IsZero is whether d is no day.
func (d Day) IsZero() bool { return d == Day{} }

// wire is the day as the API writes it, with no leading zero.
func (d Day) wire() string { return fmt.Sprintf("%d-%d-%d", d.year, d.month, d.day) }

// before is whether d is an earlier day than other.
func (d Day) before(other Day) bool {
	return d.year < other.year || d.year == other.year && (d.month < other.month ||
		d.month == other.month && d.day < other.day)
}

// Clock is a time of day, to the second. Its zero value is midnight.
type Clock struct {
	hour, minute, second int
}

// ParseClock reads a time of day written as 15:04 or 15:04:05.
func ParseClock(text string) (Clock, error) {
	const minutes = "15:04"

	layout := time.TimeOnly
	if len(text) == len(minutes) {
		layout = minutes
	}

	// time.Parse takes an hour of one digit and a fraction of a second,
	// which the length rules out.
	at, err := time.Parse(layout, text)
	if err != nil || len(text) != len(layout) {
		return Clock{}, fmt.Errorf("%w: %q is not a time written as HH:MM or HH:MM:SS", ErrArgument, text)
	}

	return clockOf(at), nil
}

func clockOf(at time.Time) Clock {
	hour, minute, second := at.Clock()

	return Clock{hour: hour, minute: minute, second: second}
}

// String writes the time as 15:04:05.
func (c Clock) String() string { return fmt.Sprintf("%02d:%02d:%02d", c.hour, c.minute, c.second) }

// wire is the time as the API writes it, with no leading zero.
func (c Clock) wire() string { return fmt.Sprintf("%d:%d:%d", c.hour, c.minute, c.second) }

// Now is the day and the time it is in the account's time zone, the one
// Cronometer cuts the account's days by. It logs in when the Client has not
// yet. An account that has no time zone has no now: ErrRefused.
func (c *Client) Now(ctx context.Context) (Day, Clock, error) {
	current, _, err := c.session(ctx, "")
	if err != nil {
		return Day{}, Clock{}, err
	}

	if current.zone == nil {
		return Day{}, Clock{}, fmt.Errorf("%w: the account has no time zone; set one in Cronometer", ErrRefused)
	}

	now := time.Now().In(current.zone)

	return dayOf(now), clockOf(now), nil
}
