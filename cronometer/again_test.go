package cronometer_test

import (
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forkcloser/go-xhttp/retry"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// The rule (docs/design.md, "What is sent again"):
//
//   - a request that reads the account says of itself that it may be sent
//     twice, by net/http's own rule, an Idempotency-Key with no value, and
//     nothing of that is sent to Cronometer;
//   - a request that changes the account says nothing, the login included;
//   - so under a transport that sends again what failed, a read that failed
//     is sent again and a change is sent once, whatever it was answered.

// reads is every route that reads the account and changes nothing of it.
// The reading of a recipe's ingredients is one: Cronometer reads the list
// and keeps nothing of it, and the recipe is made by another request.
func reads() []string {
	return []string{
		"/api/v2/all_legacy_activities", "/api/v2/find_food", "/api/v2/get_activity_forest",
		"/api/v2/get_biometrics", "/api/v2/get_diary", "/api/v2/get_fasting_stats",
		"/api/v2/get_fasting_with_date_range", "/api/v2/get_food", "/api/v2/get_foods",
		"/api/v2/get_macro_schedules", "/api/v2/get_macro_target_templates", "/api/v2/get_metrics",
		"/api/v2/get_nutrients", "/api/v2/get_nutrition_scores", "/api/v2/get_profile",
		"/api/v2/get_recent_foods", "/api/v2/get_targets", "/api/v2/import_recipe",
		"/api/v2/poll_async_result",
	}
}

// changes is every route that changes the account, or may. The removal of
// a diary's entries is not among them: it is a DELETE, which HTTP defines
// as a request that may be sent twice.
func changes() []string {
	return []string{
		"/api/v2/add_biometric", "/api/v2/add_exercise", "/api/v2/add_food", "/api/v2/add_serving",
		"/api/v2/copy", "/api/v2/del_food", "/api/v2/delete_recent_foods", "/api/v2/edit_serving",
		"/api/v2/edit_target", "/api/v2/login", "/api/v2/set_complete",
		"/api/v2/set_pref", "/photoupload",
	}
}

// counted is a transport that counts the requests it carries, by path, and
// those among them that say they may be sent twice.
type counted struct {
	base   http.RoundTripper
	mu     sync.Mutex
	seen   map[string]int
	marked map[string]int
}

func (c *counted) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()

	if c.seen == nil {
		c.seen, c.marked = map[string]int{}, map[string]int{}
	}

	c.seen[req.URL.Path]++

	// The header's presence is what a transport reads, whatever its value.
	if _, says := req.Header["Idempotency-Key"]; says {
		c.marked[req.URL.Path]++
	}

	c.mu.Unlock()

	return c.base.RoundTrip(req)
}

// paths is how many requests were carried to each path, and how many of
// them said they may be sent twice.
func (c *counted) paths() (seen, marked map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return maps.Clone(c.seen), maps.Clone(c.marked)
}

// TestSentAgain: every route of the client, each failing the first time it
// is reached, under a transport that sends again what failed. Every request
// to a route that reads says it may be sent twice, and none to a route that
// changes, from whichever method it came and whether it failed or not; so
// every read was sent again and no change was. No request reached
// Cronometer with the header by which a read says what it is.
func TestSentAgain(t *testing.T) {
	t.Parallel()

	api := cronometertest.New()
	t.Cleanup(api.Close)

	fixedAccount(api)
	api.Prefs["weightInKG"] = 80.0
	api.Import = cronometertest.Import{Reading: 2, Read: hotDog()}

	var (
		mu     sync.Mutex
		failed = map[string]bool{}
	)

	api.Fail = func(path string) bool {
		mu.Lock()
		defer mu.Unlock()

		first := !failed[path]
		failed[path] = true

		return first
	}

	// asked counts what the client sends, sent what reaches the network:
	// the difference is what the transport between them sent again.
	sent := &counted{base: api.Client().Transport}
	asked := &counted{base: retry.NewTransport(sent, retry.Options{
		Retries: 2, Backoff: time.Millisecond, MaxBackoff: time.Millisecond,
	})}
	client := cronometer.New(account(), cronometer.Options{BaseURL: api.URL, HTTP: &http.Client{Transport: asked}})

	everyRoute(t, client)

	wasAsked, saidTwice := asked.paths()
	wasSent, _ := sent.paths()

	for _, route := range reads() {
		if wasAsked[route] == 0 || saidTwice[route] != wasAsked[route] {
			t.Errorf(
				"%s, a read: %d of its %d requests said they may be sent twice",
				route,
				saidTwice[route],
				wasAsked[route],
			)
		}

		if wasSent[route] != wasAsked[route]+1 {
			t.Errorf("%s, a read that failed once: asked %d times and sent %d", route, wasAsked[route], wasSent[route])
		}

		delete(wasAsked, route)
	}

	for _, route := range changes() {
		if wasAsked[route] == 0 || saidTwice[route] != 0 {
			t.Errorf(
				"%s, a change: %d of its %d requests said they may be sent twice",
				route,
				saidTwice[route],
				wasAsked[route],
			)
		}

		if wasSent[route] != wasAsked[route] {
			t.Errorf(
				"%s, a change that failed once: asked %d times and sent %d",
				route,
				wasAsked[route],
				wasSent[route],
			)
		}

		delete(wasAsked, route)
	}

	// What is left is the removal, sent again by its method and not by
	// what it says.
	for route, count := range wasAsked {
		if !strings.HasPrefix(route, "/api/v3/user/") || saidTwice[route] != 0 || wasSent[route] != count+1 {
			t.Errorf("%s: asked %d times, %d saying twice, and sent %d", route, count, saidTwice[route], wasSent[route])
		}
	}

	for _, request := range api.Requests() {
		for name := range request.Header {
			if strings.Contains(strings.ToLower(name), "idempotency") {
				t.Fatalf("%s was sent %s", request.Path, name)
			}
		}
	}
}

// everyRoute calls the client until every route of it was reached and
// answered: a call whose change failed is made again, as a person would.
func everyRoute(t *testing.T, client *cronometer.Client) {
	t.Helper()

	var (
		today          = day(t, march7)
		entry, note    string
		custom, cooked int64
		amount         = 2.0
		oats           = []cronometer.Ingredient{{FoodID: cronometertest.OatsID, Grams: 150}}
		eventually     = func(what string, call func() error) {
			t.Helper()

			var err error

			// A call reaches four routes that change at the most, each
			// failing once.
			for range 6 {
				if err = call(); err == nil {
					return
				}
			}

			t.Fatalf("%s: %v", what, err)
		}
	)

	for _, step := range []struct {
		what string
		call func() error
	}{
		{"Diary", func() error { _, err := client.Diary(t.Context(), today); return err }},
		{"Search", func() error { _, err := client.Search(t.Context(), "oats"); return err }},
		{"Food", func() error { _, err := client.Food(t.Context(), cronometertest.OatsID); return err }},
		{"Recent", func() error { _, err := client.Recent(t.Context()); return err }},
		{"Nutrients", func() error { _, err := client.Nutrients(t.Context()); return err }},
		{"Activities", func() error { _, err := client.Activities(t.Context()); return err }},
		{"Metrics", func() error { _, err := client.Metrics(t.Context()); return err }},
		{"Biometrics", func() error {
			_, err := client.Biometrics(t.Context(), cronometertest.WeightID, cronometertest.KilogramsID, today, today)

			return err
		}},
		{"Targets", func() error { _, err := client.Targets(t.Context()); return err }},
		{"MacroSchedules", func() error { _, err := client.MacroSchedules(t.Context()); return err }},
		{"MacroTemplates", func() error { _, err := client.MacroTemplates(t.Context()); return err }},
		{"Fasts", func() error { _, err := client.Fasts(t.Context(), today, today); return err }},
		{"FastingStats", func() error { _, err := client.FastingStats(t.Context()); return err }},
		{"Add", func() (err error) {
			entry, err = client.Add(t.Context(), cronometer.Serving{
				Day: today, Group: 1, FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Amount: 1,
			})

			return err
		}},
		{"Change", func() error {
			return client.Change(t.Context(), today, entry, cronometer.Change{Amount: &amount})
		}},
		// A day's nutrition is asked for when the day has an entry.
		{"Nutrition", func() error { _, err := client.Nutrition(t.Context(), today); return err }},
		{"Remove", func() error { return client.Remove(t.Context(), today, serving(entry)) }},
		{"AddNote", func() (err error) {
			note, err = client.AddNote(t.Context(), cronometer.Note{Day: today, Group: 1, Text: "x"})

			return err
		}},
		{"ChangeNote", func() error { return client.ChangeNote(t.Context(), today, note, "y") }},
		{"Complete", func() error { return client.Complete(t.Context(), today, true) }},
		{"Copy", func() error { return client.Copy(t.Context(), today.Add(-1), today) }},
		{"AddExercise", func() error {
			_, err := client.AddExercise(t.Context(), cronometer.Exercise{
				Day: today, Group: 1, ActivityID: cronometertest.TreadmillID, Minutes: 15, Burned: 40,
			})

			return err
		}},
		{"AddBiometric", func() error {
			_, err := client.AddBiometric(t.Context(), cronometer.Biometric{
				Day: today, MetricID: cronometertest.WeightID, UnitID: cronometertest.KilogramsID, Value: 80,
			})

			return err
		}},
		{"AddFood", func() (err error) {
			custom, err = client.AddFood(t.Context(), cronometer.CustomFood{Name: "Oat bar", Serving: "bar", Grams: 40})

			return err
		}},
		{"ChangeFood", func() error {
			return client.ChangeFood(t.Context(), custom, cronometer.FoodChange{Name: new("Oat bars")})
		}},
		{"RetireFood", func() error { return client.RetireFood(t.Context(), custom) }},
		{"AddRecipe", func() (err error) {
			cooked, err = client.AddRecipe(t.Context(), cronometer.Recipe{Name: "Porridge", Serving: "bowl", Ingredients: oats})

			return err
		}},
		{"ChangeRecipe", func() error {
			return client.ChangeRecipe(t.Context(), cooked, cronometer.RecipeChange{Name: new("Porridges")})
		}},
		{"RemoveRecipe", func() error { return client.RemoveRecipe(t.Context(), cooked, false) }},
		{"Forget", func() error { return client.Forget(t.Context(), cronometertest.StewID) }},
		{"ImportRecipe", func() error { _, err := client.ImportRecipe(t.Context(), "one hot dog"); return err }},
		{"SetTargets", func() error {
			return client.SetTargets(t.Context(), cronometer.FixedTargets{Protein: new(160.0)})
		}},
	} {
		eventually(step.what, step.call)
	}
}
