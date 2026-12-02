package cronometer_test

// A biometric is a reading of one of Cronometer's metrics, in one of the
// metric's units (docs/design.md, "The rules"). On top of the rules the
// package promises:
//
//   - the metrics are read once for a Client;
//   - a day of an answer is read with its zeros or without, and a day that
//     is none is ErrAnswer;
//   - the diary names a biometric by its metric and its unit.

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"testing"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// TestMetrics: what can be measured, with its units, read once for the
// Client, and the caller's to change.
func TestMetrics(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	for range 2 {
		got, err := client.Metrics(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		if fmt.Sprint(got) != "[{1 Weight [{1 kg} {2 lbs}]} {8 Body Fat [{13 %}]}]" {
			t.Fatalf("metrics: %v", got)
		}

		got[0].Name, got[0].Units[0].Name = "changed", "by the caller"
	}

	if read := asked(api, "/api/v2/get_metrics"); read != 1 {
		t.Fatalf("the metrics were read %d times, want once", read)
	}
}

// TestBiometrics: a metric's readings between two days, both included, by
// the rule's body, the days of the answer read with their zeros.
func TestBiometrics(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	api.Log("2026-3-5", map[string]any{"type": "Biometric", "metricId": 1, "amount": 82})
	api.Log("2026-3-6", map[string]any{"type": "Biometric", "metricId": 1, "amount": 81})
	api.Log("2026-3-6", map[string]any{"type": "Biometric", "metricId": 8, "amount": 20})
	api.Log(march7Wire, map[string]any{"type": "Biometric", "metricId": 1, "amount": 80})
	api.Log("2026-3-8", map[string]any{"type": "Biometric", "metricId": 1, "amount": 79})

	got, err := client.Biometrics(t.Context(), cronometertest.WeightID, cronometertest.PoundsID,
		day(t, "2026-03-06"), day(t, march7))
	if err != nil {
		t.Fatal(err)
	}

	if fmt.Sprint(got) != "[{2026-03-06 81} {2026-03-07 80}]" {
		t.Fatalf("readings: %v", got)
	}

	requests := api.Requests()

	sent := body(t, requests[len(requests)-1])
	if fmt.Sprintf("%v %v %v %v", sent["metricId"], sent["unitId"], sent["start"], sent["end"]) !=
		"1 2 2026-3-6 2026-3-7" {
		t.Fatalf("sent %v", sent)
	}

	if got, err = client.Biometrics(t.Context(), 1, 1, day(t, march7), day(t, march7)); err != nil ||
		fmt.Sprint(got) != "[{2026-03-07 80}]" {
		t.Fatalf("one day: %v %v", got, err)
	}

	made := len(api.Requests())

	for name, days := range map[string][2]cronometer.Day{
		"back to front": {day(t, march7), day(t, "2026-03-06")},
		"a year back":   {day(t, march7), day(t, "2025-12-31")},
		"from no day":   {{}, day(t, march7)},
		"to no day":     {day(t, march7), {}},
	} {
		if _, err = client.Biometrics(t.Context(), 1, 1, days[0], days[1]); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if sentMore := len(api.Requests()) - made; sentMore != 0 {
		t.Fatalf("%d requests for readings that cannot be asked for", sentMore)
	}
}

// TestBiometricsDays: a day of an answer is read as an answer writes it or
// as a request does; one the calendar does not have, or that is no day, is
// ErrAnswer.
func TestBiometricsDays(t *testing.T) {
	t.Parallel()

	for written, want := range map[string]string{
		"2026-03-07": "2026-03-07",
		"2026-3-7":   "2026-03-07",
		"2024-02-29": "2024-02-29",
		"2026-02-30": "",
		"2026-13-01": "",
		"2026-00-10": "",
		"0000-03-07": "",
		"2026-03":    "",
		"2026-3-7-1": "",
		"2026-3-x":   "",
		"-2026-3-7":  "",
		"":           "",
	} {
		answer := fmt.Sprintf(`{"id":1,"sessionKey":"k","data":[{"day":%q,"value":80}]}`, written)
		client := cronometer.New(account(), cronometer.Options{
			HTTP: &http.Client{Transport: answering{status: http.StatusOK, answer: []byte(answer)}},
		})

		got, err := client.Biometrics(t.Context(), 1, 1, day(t, march7), day(t, march7))

		switch {
		case want == "" && !errors.Is(err, cronometer.ErrAnswer):
			t.Errorf("a day written %q: %v %v", written, got, err)
		case want != "" && (err != nil || len(got) != 1 || got[0].Day.String() != want || got[0].Value != 80):
			t.Errorf("a day written %q: %v %v, want %s", written, got, err, want)
		}
	}
}

// TestBiometricsNoValue: a reading that has no value, or a value of
// nothing, is ErrAnswer: it is not read as a reading of zero.
func TestBiometricsNoValue(t *testing.T) {
	t.Parallel()

	for _, reading := range []string{`{"day":"2026-03-07"}`, `{"day":"2026-03-07","value":null}`} {
		answer := `{"id":1,"sessionKey":"k","data":[{"day":"2026-03-06","value":0},` + reading + `]}`
		client := cronometer.New(account(), cronometer.Options{
			HTTP: &http.Client{Transport: answering{status: http.StatusOK, answer: []byte(answer)}},
		})

		got, err := client.Biometrics(t.Context(), 1, 1, day(t, "2026-03-06"), day(t, march7))
		if !errors.Is(err, cronometer.ErrAnswer) || got != nil {
			t.Errorf("the reading %s: %v %v", reading, got, err)
		}
	}
}

// TestAddBiometric: a reading is recorded as the rule's body; the id is
// the one Cronometer gave; a reading that is none is not sent.
func TestAddBiometric(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	id, err := client.AddBiometric(t.Context(), cronometer.Biometric{
		Day: day(t, march7), MetricID: cronometertest.WeightID, UnitID: cronometertest.PoundsID, Value: 165.5,
	})
	if err != nil {
		t.Fatal(err)
	}

	requests := api.Requests()

	sent := at[map[string]any](t, body(t, requests[len(requests)-1]), "biometric")
	want := "map[amount:165.5 biometricId:0 day:2026-3-7 externalId:<nil> meta:<nil> metricId:1 order:1 " +
		"source:<nil> type:Biometric unitId:2 userId:4242]"

	if fmt.Sprint(sent) != want {
		t.Fatalf("sent %v, want %s", sent, want)
	}

	if logged := api.Entries(march7Wire); len(logged) != 1 || fmt.Sprint(logged[0]["biometricId"]) != id || id == "" {
		t.Fatalf("logged %v, answered %q", logged, id)
	}

	// Nothing is a reading: a body fat of none.
	if _, err = client.AddBiometric(t.Context(), cronometer.Biometric{
		Day: day(t, march7), MetricID: cronometertest.BodyFatID, UnitID: cronometertest.PercentID,
	}); err != nil {
		t.Fatalf("a reading of zero: %v", err)
	}

	_, err = client.AddBiometric(t.Context(), cronometer.Biometric{Day: day(t, march7), MetricID: 2, Value: 1})
	if !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a metric Cronometer does not have: %v", err)
	}

	made := asked(api, "/api/v2/add_biometric")

	for name, bad := range map[string]cronometer.Biometric{
		"no day":       {MetricID: 1, UnitID: 1, Value: 80},
		"below zero":   {Day: day(t, march7), MetricID: 1, UnitID: 1, Value: -0.1},
		"no number":    {Day: day(t, march7), MetricID: 1, UnitID: 1, Value: math.NaN()},
		"endless":      {Day: day(t, march7), MetricID: 1, UnitID: 1, Value: math.Inf(1)},
		"endless less": {Day: day(t, march7), MetricID: 1, UnitID: 1, Value: math.Inf(-1)},
	} {
		if _, err = client.AddBiometric(t.Context(), bad); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := asked(api, "/api/v2/add_biometric"); got != made {
		t.Fatalf("%d readings that cannot be sent were sent", got-made)
	}
}

// TestDiaryNamesBiometrics: a biometric of the diary has its metric's name
// and its unit's; one of a metric or a unit Cronometer does not have has
// neither, and one that came with a name keeps it; a day with no biometric
// reads no metric.
func TestDiaryNamesBiometrics(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	api.Log(march7Wire, oats(1, 40))

	if _, err := client.Diary(t.Context(), day(t, march7)); err != nil {
		t.Fatal(err)
	}

	if got := asked(api, "/api/v2/get_metrics"); got != 0 {
		t.Fatalf("a day with no biometric read the metrics %d times", got)
	}

	api.Log(march7Wire, map[string]any{"type": "Biometric", "metricId": 1, "unitId": 2, "amount": 165.5})
	api.Log(march7Wire, map[string]any{"type": "Biometric", "metricId": 1, "unitId": 9, "amount": 1})
	api.Log(march7Wire, map[string]any{"type": "Biometric", "metricId": 2, "unitId": 1, "amount": 1})
	api.Log(march7Wire, map[string]any{
		"type": "Biometric", "name": "On waking", "metricId": 1, "unitId": 1, "amount": 1,
	})

	diary, err := client.Diary(t.Context(), day(t, march7))
	if err != nil {
		t.Fatal(err)
	}

	if len(diary.Entries) != 5 {
		t.Fatalf("entries: %+v", diary.Entries)
	}

	named, noUnit, noMetric, own := diary.Entries[1], diary.Entries[2], diary.Entries[3], diary.Entries[4]
	if named.Name != "Weight" || named.Unit != "lbs" || named.Value != 165.5 ||
		noUnit.Name != "Weight" || noUnit.Unit != "" || noMetric.Name != "" || noMetric.Unit != "" ||
		own.Name != "On waking" || own.Unit != "kg" {
		t.Fatalf("the biometrics: %+v", diary.Entries[1:])
	}
}
