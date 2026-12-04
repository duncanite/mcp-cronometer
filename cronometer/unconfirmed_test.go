package cronometer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// The rule (docs/design.md, "A change with no answer may be made"):
//
//   - a request that changes the account and was sent, or may have been,
//     with nothing of Cronometer's to say what became of it, fails with
//     ErrUnconfirmed: its answer was lost, is of a server that could not
//     answer (HTTP 500 and above), or does not say the change was made;
//   - a change Cronometer refused, one no connection was made for, one
//     asked under a context that is done, one that follows a login that
//     failed, and any read, do not;
//   - shares, which are three changes, go by what the account says after
//     them and not by which request failed (targets_test.go).

// losing is a transport that carries the requests to one path and loses
// their answers.
type losing struct {
	base http.RoundTripper
	path string
}

func (l losing) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := l.base.RoundTrip(req)
	if err != nil || !strings.HasSuffix(req.URL.Path, l.path) {
		return resp, err
	}

	_ = resp.Body.Close()

	return nil, io.ErrUnexpectedEOF
}

// saying is a transport that carries the requests to one path, while it is
// on, and gives another answer in place of Cronometer's.
type saying struct {
	base   http.RoundTripper
	path   string
	answer string
	on     bool
}

func (s *saying) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.base.RoundTrip(req)
	if err != nil || !s.on || !strings.HasSuffix(req.URL.Path, s.path) {
		return resp, err
	}

	_ = resp.Body.Close()
	resp.Body = io.NopCloser(strings.NewReader(s.answer))
	resp.ContentLength = int64(len(s.answer))
	resp.Header.Del("Content-Length")

	return resp, nil
}

// meddling is a transport that, for one path, fails the requests from the
// nth on as ones no connection was made for, or calls back once the API
// has answered one in full.
type meddling struct {
	base  http.RoundTripper
	path  string
	from  int
	seen  int
	after func()
}

var errNoLine = &net.OpError{Op: "dial", Net: "tcp", Err: net.UnknownNetworkError("no line")}

func (m *meddling) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(req.URL.Path, m.path) {
		return m.base.RoundTrip(req)
	}

	m.seen++

	if m.from > 0 && m.seen >= m.from {
		return nil, errNoLine
	}

	resp, err := m.base.RoundTrip(req)
	if err != nil || m.after == nil {
		return resp, err
	}

	// Read whole: what after does is not to cut the answer.
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if err != nil {
		return nil, err
	}

	resp.Body = io.NopCloser(bytes.NewReader(body))

	m.after()

	return resp, nil
}

// lossy is a client whose answers from one path are lost.
func lossy(t *testing.T, path string) (*cronometer.Client, *cronometertest.API) {
	t.Helper()

	api := cronometertest.New()
	t.Cleanup(api.Close)

	return cronometer.New(account(), cronometer.Options{
		BaseURL: api.URL, HTTP: &http.Client{Transport: losing{base: api.Client().Transport, path: path}},
	}), api
}

func oatsOn(t *testing.T) cronometer.Serving {
	t.Helper()

	return cronometer.Serving{
		Day: day(t, march7), Group: 1, FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Amount: 1,
	}
}

// TestUnconfirmed: a change whose answer was lost was made, and fails as
// one that may be; so does one a server could not answer.
func TestUnconfirmed(t *testing.T) {
	t.Parallel()

	client, api := lossy(t, "/api/v2/add_serving")

	if _, err := client.Add(t.Context(), oatsOn(t)); !errors.Is(err, cronometer.ErrUnconfirmed) {
		t.Fatalf("a serving whose answer was lost: %v", err)
	}

	if logged := api.Entries(march7Wire); len(logged) != 1 {
		t.Fatalf("the serving whose answer was lost: %v", logged)
	}

	client, api = lossy(t, "/photoupload")

	if _, err := client.AddNote(
		t.Context(),
		cronometer.Note{Day: day(t, march7), Group: 1, Text: "x"},
	); !errors.Is(err, cronometer.ErrUnconfirmed) || len(api.Entries(march7Wire)) != 1 {
		t.Fatalf("a note whose answer was lost: %v, %v", err, api.Entries(march7Wire))
	}

	client, api = lossy(t, "/diary-entries")

	id, err := client.Add(t.Context(), oatsOn(t))
	if err != nil {
		t.Fatal(err)
	}

	if err = client.Remove(t.Context(), day(t, march7), serving(id)); !errors.Is(err, cronometer.ErrUnconfirmed) ||
		len(api.Entries(march7Wire)) != 0 {
		t.Fatalf("a removal whose answer was lost: %v, %v", err, api.Entries(march7Wire))
	}

	client, api = connected(t)
	api.Fail = func(path string) bool { return path == "/api/v2/add_serving" }

	if _, err = client.Add(t.Context(), oatsOn(t)); !errors.Is(err, cronometer.ErrUnconfirmed) ||
		!errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a serving the server could not answer for: %v", err)
	}
}

// TestConfirmed: a failure that says the change was not made is not
// ErrUnconfirmed, and no read's is.
func TestConfirmed(t *testing.T) {
	t.Parallel()

	client, _ := connected(t)

	refused := oatsOn(t)
	refused.FoodID = 9

	if _, err := client.Add(t.Context(), refused); !errors.Is(err, cronometer.ErrRefused) ||
		errors.Is(err, cronometer.ErrUnconfirmed) {
		t.Fatalf("a serving Cronometer refused: %v", err)
	}

	// A refusal by its status: the server answered, and not that it could
	// not.
	client, api := connected(t)

	if _, err := client.Diary(t.Context(), day(t, march7)); err != nil {
		t.Fatal(err)
	}

	api.RefuseOnce(http.StatusTooManyRequests)

	if _, err := client.Add(t.Context(), oatsOn(t)); !errors.Is(err, cronometer.ErrRefused) ||
		errors.Is(err, cronometer.ErrUnconfirmed) {
		t.Fatalf("a serving refused with 429: %v", err)
	}

	api.RefuseOnce(http.StatusInternalServerError)

	if _, err := client.Add(t.Context(), oatsOn(t)); !errors.Is(err, cronometer.ErrUnconfirmed) {
		t.Fatalf("a serving answered 500: %v", err)
	}

	client, _ = lossy(t, "/api/v2/get_diary")

	if _, err := client.Diary(t.Context(), day(t, march7)); err == nil || errors.Is(err, cronometer.ErrUnconfirmed) {
		t.Fatalf("a read whose answer was lost: %v", err)
	}

	client, api = connected(t)
	api.Fail = func(path string) bool { return path == "/api/v2/login" }

	if _, err := client.Add(t.Context(), oatsOn(t)); err == nil || errors.Is(err, cronometer.ErrUnconfirmed) ||
		len(api.Entries(march7Wire)) != 0 {
		t.Fatalf("a serving after a login that failed: %v", err)
	}

	client, _ = lossy(t, "/api/v2/login")

	if _, err := client.Add(t.Context(), oatsOn(t)); err == nil || errors.Is(err, cronometer.ErrUnconfirmed) {
		t.Fatalf("a serving after a login whose answer was lost: %v", err)
	}

	// Nothing listens any more: no connection is made, and nothing sent.
	client, api = connected(t)

	if _, err := client.Diary(t.Context(), day(t, march7)); err != nil {
		t.Fatal(err)
	}

	api.Close()

	if _, err := client.Add(t.Context(), oatsOn(t)); err == nil || errors.Is(err, cronometer.ErrUnconfirmed) {
		t.Fatalf("a serving no connection was made for: %v", err)
	}
}

// TestUnanswered: a change Cronometer made and answered without saying so,
// with a success that names nothing, an object of nothing, or an id of
// null, is ErrAnswer, and ErrUnconfirmed: it is made.
func TestUnanswered(t *testing.T) {
	t.Parallel()

	today := day(t, march7)

	for _, answer := range []string{`{"result":"SUCCESS"}`, `{}`, `{"id":null,"servingId":null,"noteId":null}`} {
		for name, change := range map[string]struct {
			path string
			// made is what the test needs made first, and call the change.
			call func(client *cronometer.Client, api *cronometertest.API, replaced *saying) error
		}{
			"Add": {"/api/v2/add_serving", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				replaced.on = true
				_, err := client.Add(t.Context(), oatsOn(t))

				return err
			}},
			"Change": {"/api/v2/edit_serving", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				id, err := client.Add(t.Context(), oatsOn(t))
				if err != nil {
					t.Fatal(err)
				}

				replaced.on = true

				return client.Change(t.Context(), today, id, cronometer.Change{Amount: new(2.0)})
			}},
			"AddNote": {"/photoupload", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				replaced.on = true
				_, err := client.AddNote(t.Context(), cronometer.Note{Day: today, Group: 1, Text: "x"})

				return err
			}},
			"ChangeNote": {"/photoupload", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				id, err := client.AddNote(t.Context(), cronometer.Note{Day: today, Group: 1, Text: "x"})
				if err != nil {
					t.Fatal(err)
				}

				replaced.on = true

				return client.ChangeNote(t.Context(), today, id, "y")
			}},
			"AddExercise": {"/api/v2/add_exercise", func(client *cronometer.Client, api *cronometertest.API, replaced *saying) error {
				api.Prefs = map[string]any{"weightInKG": 80.0}
				replaced.on = true
				_, err := client.AddExercise(t.Context(), cronometer.Exercise{
					Day: today, Group: 1, ActivityID: cronometertest.TreadmillID, Minutes: 15, Burned: 40,
				})

				return err
			}},
			"AddBiometric": {"/api/v2/add_biometric", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				replaced.on = true
				_, err := client.AddBiometric(t.Context(), cronometer.Biometric{
					Day: today, MetricID: cronometertest.WeightID, UnitID: cronometertest.KilogramsID, Value: 80,
				})

				return err
			}},
			"AddFood": {"/api/v2/add_food", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				replaced.on = true
				_, err := client.AddFood(t.Context(), cronometer.CustomFood{Name: "Oat bar", Serving: "bar", Grams: 40})

				return err
			}},
			"ChangeFood": {"/api/v2/add_food", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				id, err := client.AddFood(t.Context(), cronometer.CustomFood{Name: "Oat bar", Serving: "bar", Grams: 40})
				if err != nil {
					t.Fatal(err)
				}

				replaced.on = true

				return client.ChangeFood(t.Context(), id, cronometer.FoodChange{Name: new("Oat bars")})
			}},
			"AddRecipe": {"/api/v2/add_food", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				replaced.on = true
				_, err := client.AddRecipe(t.Context(), cronometer.Recipe{
					Name: "Porridge", Serving: "bowl",
					Ingredients: []cronometer.Ingredient{{FoodID: cronometertest.OatsID, Grams: 150}},
				})

				return err
			}},
			"RemoveRecipe": {"/api/v2/del_food", func(client *cronometer.Client, _ *cronometertest.API, replaced *saying) error {
				id, err := client.AddRecipe(t.Context(), cronometer.Recipe{
					Name: "Porridge", Serving: "bowl",
					Ingredients: []cronometer.Ingredient{{FoodID: cronometertest.OatsID, Grams: 150}},
				})
				if err != nil {
					t.Fatal(err)
				}

				replaced.on = true

				return client.RemoveRecipe(t.Context(), id, false)
			}},
			"SetTargets, a preference": {"/api/v2/set_pref", func(client *cronometer.Client, api *cronometertest.API, replaced *saying) error {
				fixedAccount(api)

				replaced.on = true

				return client.SetTargets(t.Context(), cronometer.FixedTargets{WeightGoal: new(-0.5)})
			}},
			"SetTargets, a nutrient": {"/api/v2/edit_target", func(client *cronometer.Client, api *cronometertest.API, replaced *saying) error {
				fixedAccount(api)

				replaced.on = true

				return client.SetTargets(t.Context(), cronometer.FixedTargets{SodiumMax: new(2000.0)})
			}},
		} {
			// A success that names nothing is all the removal of a recipe and
			// the setting of a target have to say.
			if answer == `{"result":"SUCCESS"}` && (name == "RemoveRecipe" || strings.HasPrefix(name, "SetTargets")) {
				continue
			}

			api := cronometertest.New()
			t.Cleanup(api.Close)

			replaced := &saying{base: api.Client().Transport, path: change.path, answer: answer}
			client := cronometer.New(
				account(),
				cronometer.Options{BaseURL: api.URL, HTTP: &http.Client{Transport: replaced}},
			)

			err := change.call(client, api, replaced)
			if !errors.Is(err, cronometer.ErrUnconfirmed) || !errors.Is(err, cronometer.ErrAnswer) {
				t.Errorf("%s, answered %s: %v", name, answer, err)
			}
		}
	}
}

// TestNotSent: under a context that is done a change is not sent, and its
// failure is the context's, not that of a change that may be made.
func TestNotSent(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	if _, err := client.Diary(t.Context(), day(t, march7)); err != nil {
		t.Fatal(err)
	}

	before := len(api.Requests())

	done, cancel := context.WithCancel(t.Context())
	cancel()

	err := client.Complete(done, day(t, march7), true)
	if !errors.Is(err, context.Canceled) || errors.Is(err, cronometer.ErrUnconfirmed) ||
		!strings.Contains(said(err), "/api/v2/set_complete was not sent") {
		t.Fatalf("a change under a context that is done: %v", err)
	}

	if after := len(api.Requests()); after != before {
		t.Fatalf("%d requests were sent under a context that is done", after-before)
	}
}
