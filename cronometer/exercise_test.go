package cronometer_test

// An exercise is logged as one of Cronometer's activities, with the energy
// the caller gives and the account's own weight (docs/design.md, "The
// rules"). On top of the rules the package promises:
//
//   - the activities are read once for a Client;
//   - an exercise is not sent for an account that has no weight;
//   - the diary names an exercise by its activity when it came with no
//     name.

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// asked is how many requests the API had for a route.
func asked(api *cronometertest.API, route string) int {
	count := 0

	for _, request := range api.Requests() {
		if request.Path == route {
			count++
		}
	}

	return count
}

// TestActivities: the two catalogues, the current one by id and then the
// older, read once for the Client, and the caller's to change.
func TestActivities(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	want := []cronometer.Activity{
		{ID: cronometertest.TreadmillID, Name: "Treadmill Walking"},
		{ID: cronometertest.CyclingID, Name: "General Cycling"},
		{ID: cronometertest.WalkingID, Name: "Walking 3.0 mph, moderate", Legacy: true},
	}

	for range 2 {
		got, err := client.Activities(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("activities: %+v, want %+v", got, want)
		}

		got[0].Name = "changed by the caller"
	}

	if current, older := asked(
		api,
		"/api/v2/get_activity_forest",
	), asked(
		api,
		"/api/v2/all_legacy_activities",
	); current != 1 ||
		older != 1 {
		t.Fatalf("the catalogues were read %d and %d times, want once each", current, older)
	}
}

// TestAddExercise: an exercise is logged as the rule's body: the energy as
// what it takes away, said to be the caller's, the account's weight in
// pounds; the id is the one Cronometer gave.
func TestAddExercise(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Prefs = map[string]any{"weightInKG": 80.0}

	exercise := cronometer.Exercise{
		Day: day(t, march7), Group: 2, ActivityID: cronometertest.TreadmillID, Minutes: 15, Burned: 40,
	}

	id, err := client.AddExercise(t.Context(), exercise)
	if err != nil {
		t.Fatal(err)
	}

	requests := api.Requests()

	sent := at[map[string]any](t, body(t, requests[len(requests)-1]), "exercise")
	want := "map[activityId:1342 activitySpecId:<nil> calorieOverride:true calories:-40 day:2026-3-7 " +
		"exerciseId:<nil> externalId:<nil> meta:<nil> minutes:15 name:<nil> order:131073 source:<nil> " +
		"type:Exercise userId:4242 weight:176.4]"

	if fmt.Sprint(sent) != want {
		t.Fatalf("sent %v, want %s", sent, want)
	}

	if logged := api.Entries(march7Wire); len(logged) != 1 || fmt.Sprint(logged[0]["exerciseId"]) != id || id == "" {
		t.Fatalf("logged %v, answered %q", logged, id)
	}

	// An exercise that burned nothing takes nothing away, and no less.
	exercise.Burned = 0
	if _, err = client.AddExercise(t.Context(), exercise); err != nil {
		t.Fatal(err)
	}

	requests = api.Requests()
	if raw := requests[len(requests)-1].Body; !bytes.Contains(raw, []byte(`"calories":0,`)) {
		t.Fatalf("an exercise that burned nothing was sent as %s", raw)
	}

	exercise.ActivityID = 9
	if _, err = client.AddExercise(t.Context(), exercise); !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("an activity Cronometer does not have: %v", err)
	}

	made := asked(api, "/api/v2/add_exercise")

	for name, change := range map[string]func(*cronometer.Exercise){
		"no day":                     func(e *cronometer.Exercise) { e.Day = cronometer.Day{} },
		"a group above 7":            func(e *cronometer.Exercise) { e.Group = 8 },
		"a group below 0":            func(e *cronometer.Exercise) { e.Group = -1 },
		"no minutes":                 func(e *cronometer.Exercise) { e.Minutes = 0 },
		"minutes that are no number": func(e *cronometer.Exercise) { e.Minutes = math.NaN() },
		"endless minutes":            func(e *cronometer.Exercise) { e.Minutes = math.Inf(1) },
		"energy given back":          func(e *cronometer.Exercise) { e.Burned = -1 },
		"energy that is no number":   func(e *cronometer.Exercise) { e.Burned = math.NaN() },
	} {
		bad := cronometer.Exercise{
			Day: day(t, march7), ActivityID: cronometertest.TreadmillID, Minutes: 15, Burned: 40,
		}
		change(&bad)

		if _, err = client.AddExercise(t.Context(), bad); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := asked(api, "/api/v2/add_exercise"); got != made {
		t.Fatalf("%d exercises that cannot be sent were sent", got-made)
	}
}

// TestAddExerciseNoWeight: an account with no weight, or with one that is
// none, is sent no exercise.
func TestAddExerciseNoWeight(t *testing.T) {
	t.Parallel()

	for name, prefs := range map[string]map[string]any{
		"none":      {},
		"zero":      {"weightInKG": 0},
		"no number": {"weightInKG": "heavy"},
	} {
		client, api := connected(t)
		api.Prefs = prefs

		_, err := client.AddExercise(t.Context(), cronometer.Exercise{
			Day: day(t, march7), ActivityID: cronometertest.TreadmillID, Minutes: 15, Burned: 40,
		})
		if !errors.Is(err, cronometer.ErrRefused) || asked(api, "/api/v2/add_exercise") != 0 {
			t.Errorf("a weight of %s: %v, %d exercises sent", name, err, asked(api, "/api/v2/add_exercise"))
		}
	}
}

// TestDiaryNamesExercises: an exercise that came with no name has its
// activity's, one that came with a name keeps it, and a day with no
// exercise to name reads no catalogue.
func TestDiaryNamesExercises(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	api.Log(march7Wire, oats(1, 40))

	if _, err := client.Diary(t.Context(), day(t, march7)); err != nil {
		t.Fatal(err)
	}

	if got := asked(api, "/api/v2/get_activity_forest"); got != 0 {
		t.Fatalf("a day with no exercise read the activities %d times", got)
	}

	api.Log(march7Wire, map[string]any{"type": "Exercise", "activityId": cronometertest.WalkingID, "minutes": 20})
	api.Log(march7Wire, map[string]any{"type": "Exercise", "activityId": 9, "minutes": 20})
	api.Log(march7Wire, map[string]any{"type": "Exercise", "activityId": cronometertest.CyclingID, "name": "Commute"})

	diary, err := client.Diary(t.Context(), day(t, march7))
	if err != nil {
		t.Fatal(err)
	}

	if len(diary.Entries) != 4 || diary.Entries[1].Name != "Walking 3.0 mph, moderate" ||
		diary.Entries[2].Name != "" || diary.Entries[3].Name != "Commute" {
		t.Fatalf("the exercises: %+v", diary.Entries)
	}
}
