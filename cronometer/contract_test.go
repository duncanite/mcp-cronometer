package cronometer_test

// The contract is docs/design.md, "The rules": what Cronometer's mobile
// API takes and answers, each rule with its source, none checked against
// Cronometer's servers. cronometertest answers by those rules; these tests
// hold the client to them, and to what the package's own documentation
// promises on top:
//
//   - nothing is sent before a method is called, and one login serves the
//     calls that follow;
//   - a login leaves the account's time zone alone;
//   - a session Cronometer forgot is asked for again, once, on either
//     protocol;
//   - no redirect is followed: where one leads is sent nothing;
//   - a refused login is ErrCredentials and is final for the Client;
//   - an error of the connection is none of the package's;
//   - an entry goes back to the API whole, its ids exact;
//   - a removal that removed nothing is an error;
//   - credentials show in no formatted value, log record or JSON.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// march7 is a day whose month and day take one digit on the wire.
const (
	march7     = "2026-03-07"
	march7Wire = "2026-3-7"
)

func account() cronometer.Credentials {
	return cronometer.Credentials{Email: cronometertest.Email, Password: cronometertest.Password}
}

func connected(t *testing.T) (*cronometer.Client, *cronometertest.API) {
	t.Helper()

	api := cronometertest.New()
	t.Cleanup(api.Close)

	return cronometer.New(account(), cronometer.Options{BaseURL: api.URL, HTTP: api.Client()}), api
}

// serving names a serving by its id.
func serving(id string) cronometer.Ref { return cronometer.Ref{Kind: cronometer.KindServing, ID: id} }

func day(t *testing.T, text string) cronometer.Day {
	t.Helper()

	parsed, err := cronometer.ParseDay(text)
	if err != nil {
		t.Fatal(err)
	}

	return parsed
}

// body is a recorded request's body, its numbers as written.
func body(t *testing.T, request cronometertest.Request) map[string]any {
	t.Helper()

	decoder := json.NewDecoder(bytes.NewReader(request.Body))
	decoder.UseNumber()

	var decoded map[string]any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("%s %s: %v", request.Method, request.Path, err)
	}

	return decoded
}

// oats is a serving of the fake's oats, as the diary holds one.
func oats(group int, grams float64) map[string]any {
	return map[string]any{
		"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID,
		"grams": grams, "order": group<<16 | 1,
	}
}

// at is the field of a decoded body, which is a T or the test fails.
func at[T any](t *testing.T, from map[string]any, key string) T {
	t.Helper()

	value, isT := from[key].(T)
	if !isT {
		t.Fatalf("%q is %v, want a %T", key, from[key], value)
	}

	return value
}

// first is the first entry the fake holds for the seventh of March.
func first(t *testing.T, api *cronometertest.API) map[string]any {
	t.Helper()

	entries := api.Entries(march7Wire)
	if len(entries) == 0 {
		t.Fatalf("the fake holds no entry for %s", march7Wire)
	}

	return entries[0]
}

func classed(err error) bool {
	return errors.Is(err, cronometer.ErrCredentials) || errors.Is(err, cronometer.ErrRefused) ||
		errors.Is(err, cronometer.ErrAnswer) || errors.Is(err, cronometer.ErrArgument)
}

func near(got, want float64) bool { return math.Abs(got-want) < 1e-9 }

// TestLogin: nothing is sent until a method is called; the first call
// logs in, by the rule's body, with no time zone and no session; the
// session goes with every call after it, and one login serves them.
func TestLogin(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	if sent := api.Requests(); len(sent) != 0 {
		t.Fatalf("New sent %d requests", len(sent))
	}

	for range 2 {
		if _, err := client.Search(t.Context(), "oats"); err != nil {
			t.Fatal(err)
		}
	}

	if got := api.Logins(); got != 1 {
		t.Fatalf("%d logins for two calls, want 1", got)
	}

	if zone := api.ZoneWritten(); zone != "" {
		t.Fatalf("the login wrote the time zone %q into the account", zone)
	}

	sent := api.Requests()
	login := body(t, sent[0])

	if sent[0].Path != "/api/v2/login" || sent[0].Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("first request: %s, labelled %q", sent[0].Path, sent[0].Header.Get("Content-Type"))
	}

	if zone, has := login["timezone"]; !has || zone != nil {
		t.Fatalf("login timezone: %v, present %t; want a null", zone, has)
	}

	auth := at[map[string]any](t, login, "auth")
	want := map[string]any{
		"userId": nil, "token": nil, "api": json.Number("3"), "os": "Android", "build": "2807", "flavour": "free",
	}

	if fmt.Sprint(auth) != fmt.Sprint(want) {
		t.Fatalf("login auth: %v, want %v", auth, want)
	}

	auth = at[map[string]any](t, body(t, sent[1]), "auth")
	if auth["token"] != "session-1" || auth["userId"] != json.Number("4242") || auth["api"] != json.Number("3") {
		t.Fatalf("a call's auth: %v", auth)
	}
}

// TestCredentialsRefused: a login Cronometer refuses is ErrCredentials,
// with what Cronometer said, and the Client asks no more.
func TestCredentialsRefused(t *testing.T) {
	t.Parallel()

	api := cronometertest.New()
	t.Cleanup(api.Close)

	client := cronometer.New(
		cronometer.Credentials{Email: cronometertest.Email, Password: "another"},
		cronometer.Options{BaseURL: api.URL, HTTP: api.Client()},
	)

	for range 3 {
		_, err := client.Search(t.Context(), "oats")
		if !errors.Is(err, cronometer.ErrCredentials) || !strings.Contains(err.Error(), "Invalid email or password") {
			t.Fatalf("got %v", err)
		}
	}

	if got := api.Logins(); got != 1 {
		t.Fatalf("%d logins after a refusal, want 1", got)
	}
}

// TestSecondFactor: an account that asks for a second factor is
// ErrCredentials, and the error says why.
func TestSecondFactor(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.SecondFactor = true

	_, _, err := client.Now(t.Context())
	if !errors.Is(err, cronometer.ErrCredentials) || !strings.Contains(err.Error(), "two-factor") {
		t.Fatalf("got %v", err)
	}
}

// TestSessionRenewed: a session Cronometer forgot is asked for again,
// once, and the call succeeds, on the first protocol and on the second.
func TestSessionRenewed(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	logged := api.Log(march7Wire, oats(1, 40))

	if _, err := client.Search(t.Context(), "oats"); err != nil {
		t.Fatal(err)
	}

	api.Expire()

	if _, err := client.Search(t.Context(), "oats"); err != nil {
		t.Fatalf("first protocol, after the session was forgotten: %v", err)
	}

	if got := api.Logins(); got != 2 {
		t.Fatalf("%d logins, want 2", got)
	}

	// Remove reads the diary first, which would renew the session: the
	// session is forgotten between that read and the removal.
	api.ExpireBefore(http.MethodDelete)

	if err := client.Remove(t.Context(), day(t, march7), serving(logged)); err != nil {
		t.Fatalf("second protocol, after the session was forgotten: %v", err)
	}

	if got := api.Logins(); got != 3 {
		t.Fatalf("%d logins, want 3", got)
	}
}

// TestSessionRefusedByStatus: a 401 and a 403 are the session's refusal
// too: it is asked for again, once, and the call succeeds.
func TestSessionRefusedByStatus(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		client, api := connected(t)

		if _, err := client.Search(t.Context(), "oats"); err != nil {
			t.Fatal(err)
		}

		api.RefuseOnce(status)

		if _, err := client.Search(t.Context(), "oats"); err != nil {
			t.Fatalf("after a %d: %v", status, err)
		}

		if got := api.Logins(); got != 2 {
			t.Fatalf("%d logins after a %d, want 2", got, status)
		}
	}
}

// TestNoRedirect: a redirect is ErrRefused and is not followed, at login,
// whose body has the password, and on the second protocol, whose header has
// the session: where it leads is sent nothing.
func TestNoRedirect(t *testing.T) {
	t.Parallel()

	var elsewhere atomic.Int64

	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	t.Cleanup(other.Close)

	client, api := connected(t)
	logged := api.Log(march7Wire, oats(1, 40))

	api.RedirectTo(http.MethodDelete, other.URL)

	if err := client.Remove(t.Context(), day(t, march7), serving(logged)); !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a removal that is redirected: %v", err)
	}

	client, api = connected(t)
	api.RedirectTo(http.MethodPost, other.URL)

	if _, err := client.Search(t.Context(), "oats"); !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a login that is redirected: %v", err)
	}

	if got := elsewhere.Load(); got != 0 {
		t.Fatalf("%d requests followed a redirect", got)
	}

	if got := api.Logins(); got != 0 {
		t.Fatalf("%d logins were answered", got)
	}
}

// TestRefused: a status that is no success is ErrRefused, at login too,
// where it is not final: the next call logs in again.
func TestRefused(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Status = http.StatusInternalServerError

	if _, err := client.Search(t.Context(), "oats"); !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a 500 at login: %v", err)
	}

	api.Status = 0

	if _, err := client.Search(t.Context(), "oats"); err != nil {
		t.Fatalf("after the 500: %v", err)
	}

	api.Status = http.StatusBadGateway

	if _, err := client.Search(t.Context(), "oats"); !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a 502 on a call: %v", err)
	}
}

// TestTransportError: an error of the connection is the transport's, and
// none of the package's.
func TestTransportError(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Close()

	_, err := client.Search(t.Context(), "oats")
	if err == nil || classed(err) {
		t.Fatalf("got %v", err)
	}
}

// TestAnswerBound: an answer is read up to 16 MiB, and one byte more is
// ErrAnswer.
func TestAnswerBound(t *testing.T) {
	t.Parallel()

	const limit = 16 << 20

	for _, size := range []int{limit, limit + 1} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			open := `{"id":1,"sessionKey":"k","timezone":null,"pad":"`
			_, _ = w.Write([]byte(open + strings.Repeat("x", size-len(open)-2) + `"}`))
		}))
		t.Cleanup(server.Close)

		client := cronometer.New(account(), cronometer.Options{BaseURL: server.URL, HTTP: server.Client()})

		// Now logs in and asks nothing more: the login's answer is the one
		// measured. The account has no zone, which is the answer at the
		// limit.
		_, _, err := client.Now(t.Context())

		switch {
		case size == limit && !errors.Is(err, cronometer.ErrRefused):
			t.Fatalf("%d bytes: %v", size, err)
		case size > limit && !errors.Is(err, cronometer.ErrAnswer):
			t.Fatalf("%d bytes: %v", size, err)
		}
	}
}

// TestNow: now is in the account's time zone; an account with none has no
// now; a zone that is no zone is ErrAnswer.
func TestNow(t *testing.T) {
	t.Parallel()

	client, _ := connected(t)

	zone, err := time.LoadLocation(cronometertest.Zone)
	if err != nil {
		t.Fatal(err)
	}

	before := time.Now().In(zone)

	today, clock, err := client.Now(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	after := time.Now().In(zone)

	got, err := time.ParseInLocation(time.DateTime, today.String()+" "+clock.String(), zone)
	if err != nil {
		t.Fatal(err)
	}

	if got.Before(before.Truncate(time.Second)) || got.After(after) {
		t.Fatalf("now is %s, between %s and %s", got, before, after)
	}

	client, api := connected(t)
	api.Zone = ""

	if _, _, err = client.Now(t.Context()); !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("an account with no zone: %v", err)
	}

	client, api = connected(t)
	api.Zone = "Mars/Olympus_Mons"

	if _, _, err = client.Now(t.Context()); !errors.Is(err, cronometer.ErrAnswer) {
		t.Fatalf("a zone that is none: %v", err)
	}
}

// TestSearchAndFood: a search gives the foods and the measure proposed for
// each; a food has its measures and its nutrients, named from the
// account's catalogue, and one the catalogue does not have keeps its id.
func TestSearchAndFood(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	hits, err := client.Search(t.Context(), "oats")
	if err != nil {
		t.Fatal(err)
	}

	want := cronometer.Hit{
		ID: cronometertest.OatsID, Name: "Rolled oats", Source: "NCCDB",
		MeasureID: cronometertest.OatsCupID, Measure: "g",
	}
	if len(hits) != 1 || hits[0] != want {
		t.Fatalf("hits: %+v", hits)
	}

	food, err := client.Food(t.Context(), cronometertest.StewID)
	if err != nil {
		t.Fatal(err)
	}

	serving := cronometer.Measure{ID: cronometertest.StewServingID, Name: "serving", Quantity: 1, Servings: true}
	if food.Name != "Lentil stew" || len(food.Measures) != 1 || food.Measures[0] != serving {
		t.Fatalf("food: %+v", food)
	}

	food, err = client.Food(t.Context(), cronometertest.OatsID)
	if err != nil {
		t.Fatal(err)
	}

	cup := cronometer.Measure{ID: cronometertest.OatsCupID, Name: "cup", Quantity: 1, Grams: 80}
	if food.DefaultMeasureID != cronometertest.OatsCupID || food.Measures[1] != cup {
		t.Fatalf("food: %+v", food)
	}

	energy := cronometer.Content{
		Nutrient: cronometer.Nutrient{ID: cronometertest.Energy, Name: "Energy", Unit: "kcal", Category: "General"},
		Amount:   380,
	}
	fiber := cronometer.Content{Nutrient: cronometer.Nutrient{ID: cronometertest.Fiber}, Amount: 10}

	if len(food.Nutrients) != 5 || food.Nutrients[0] != energy || food.Nutrients[4] != fiber {
		t.Fatalf("nutrients: %+v", food.Nutrients)
	}

	before := len(api.Requests())

	if _, err = client.Search(t.Context(), " "); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("an empty query: %v", err)
	}

	if len(api.Requests()) != before {
		t.Fatal("an empty query was sent")
	}

	if _, err = client.Food(t.Context(), 9); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("a food that is none: %v", err)
	}
}

// TestDiary: a day's entries in the diary's order, each serving with its
// food's name and what its amount holds, in grams or in servings; the
// account's groups, its own names over the defaults; the day's energy.
func TestDiary(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Prefs = map[string]any{"DG02": "Brunch", "DG05ON": "false", "DG06ON": true}

	first := api.Log(march7Wire, oats(1, 40))
	api.Log(march7Wire, map[string]any{
		"foodId": cronometertest.StewID, "measureId": cronometertest.StewServingID, "grams": 2, "order": 3<<16 | 1,
	})
	api.Log(march7Wire, map[string]any{"type": "Photo", "name": "felt fine", "order": 3<<16 | 2})
	api.Log(march7Wire, map[string]any{"foodId": 9, "measureId": 1, "grams": 10, "order": 4<<16 | 1})

	diary, err := client.Diary(t.Context(), day(t, march7))
	if err != nil {
		t.Fatal(err)
	}

	if sent := api.Requests(); body(t, sent[1])["day"] != march7Wire {
		t.Fatalf("the day was sent as %v", body(t, sent[1])["day"])
	}

	if diary.Day.String() != march7 || len(diary.Entries) != 4 {
		t.Fatalf("diary: %+v", diary)
	}

	grams := diary.Entries[0]
	if grams.ID != first || grams.Kind != cronometer.KindServing || grams.Name != "Rolled oats" ||
		grams.Group != 1 || grams.Measure != "g" || grams.Amount != 40 || grams.Servings ||
		!near(grams.Macros.Energy, 152) || !near(grams.Macros.Protein, 5.2) ||
		!near(grams.Macros.Carbs, 27.2) || !near(grams.Macros.Fat, 2.6) {
		t.Fatalf("a serving in grams: %+v %+v", grams, grams.Macros)
	}

	servings := diary.Entries[1]
	if servings.Name != "Lentil stew" || servings.Group != 3 || servings.Amount != 2 || !servings.Servings ||
		!near(servings.Macros.Energy, 600) || !near(servings.Macros.Fat, 14) {
		t.Fatalf("a serving in servings: %+v %+v", servings, servings.Macros)
	}

	// A kind this client does not know is listed, and has no id.
	photo := cronometer.Entry{Kind: "Photo", Name: "felt fine", Group: 3}
	if diary.Entries[2] != photo {
		t.Fatalf("an entry of an unknown kind: %+v", diary.Entries[2])
	}

	if unknown := diary.Entries[3]; unknown.Name != "" || unknown.Macros != nil || unknown.FoodID != 9 {
		t.Fatalf("a serving of a food Cronometer did not return: %+v", unknown)
	}

	want := []cronometer.Group{
		{Number: 0, Name: "Uncategorized", Enabled: true},
		{Number: 1, Name: "Brunch", Enabled: true},
		{Number: 2, Name: "Lunch", Enabled: true},
		{Number: 3, Name: "Dinner", Enabled: true},
		{Number: 4, Name: "Snacks", Enabled: false},
		{Number: 5, Name: "Group 6", Enabled: true},
		{Number: 6, Name: "Group 7", Enabled: false},
		{Number: 7, Name: "Group 8", Enabled: false},
	}
	if fmt.Sprint(diary.Groups) != fmt.Sprint(want) {
		t.Fatalf("groups: %+v", diary.Groups)
	}

	if diary.Energy == nil || diary.Energy.Target != 2000 || !near(diary.Energy.Consumed, 752) {
		t.Fatalf("energy: %+v", diary.Energy)
	}

	if _, err = client.Diary(t.Context(), cronometer.Day{}); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("no day: %v", err)
	}
}

// TestAdd: a serving is logged as the rule's body, the day and the time
// with no leading zero, the group above the order's sixteen low bits; the
// id is the one Cronometer gave; what cannot be sent is not.
func TestAdd(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	at, err := cronometer.ParseClock("08:05")
	if err != nil {
		t.Fatal(err)
	}

	serving := cronometer.Serving{
		Day: day(t, march7), Time: at, Group: 2,
		FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Amount: 80,
	}

	id, err := client.Add(t.Context(), serving)
	if err != nil {
		t.Fatal(err)
	}

	logged := api.Entries(march7Wire)
	want := map[string]any{
		"order": json.Number("131073"), "day": march7Wire, "time": "8:5:0", "offset": nil, "source": nil,
		"userId": json.Number("4242"), "servingId": json.Number(id), "type": "Serving",
		"foodId": json.Number("1001"), "measureId": json.Number("12"), "grams": json.Number("80"),
		"translationId": json.Number("0"),
	}

	if len(logged) != 1 || fmt.Sprint(logged[0]) != fmt.Sprint(want) {
		t.Fatalf("logged %v, want %v", logged, want)
	}

	refused := serving
	refused.FoodID = 9

	if _, err = client.Add(t.Context(), refused); !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a food Cronometer refuses: %v", err)
	}

	before := len(api.Requests())

	for name, change := range map[string]func(*cronometer.Serving){
		"no day":         func(s *cronometer.Serving) { s.Day = cronometer.Day{} },
		"group -1":       func(s *cronometer.Serving) { s.Group = -1 },
		"group 8":        func(s *cronometer.Serving) { s.Group = 8 },
		"amount 0":       func(s *cronometer.Serving) { s.Amount = 0 },
		"amount -1":      func(s *cronometer.Serving) { s.Amount = -1 },
		"amount NaN":     func(s *cronometer.Serving) { s.Amount = math.NaN() },
		"amount +Inf":    func(s *cronometer.Serving) { s.Amount = math.Inf(1) },
		"amount -Inf":    func(s *cronometer.Serving) { s.Amount = math.Inf(-1) },
		"amount -0":      func(s *cronometer.Serving) { s.Amount = math.Copysign(0, -1) },
		"smallest group": func(s *cronometer.Serving) { s.Group = 0 },
		"largest group":  func(s *cronometer.Serving) { s.Group = 7 },
	} {
		bad := serving
		change(&bad)

		_, err = client.Add(t.Context(), bad)
		if valid := strings.HasSuffix(name, "est group"); valid != (err == nil) ||
			!valid && !errors.Is(err, cronometer.ErrArgument) {
			t.Fatalf("%s: %v", name, err)
		}
	}

	if sent := len(api.Requests()) - before; sent != 2 {
		t.Fatalf("%d requests for two servings that can be sent and nine that cannot", sent)
	}
}

// TestChange: a serving goes back whole, with what changed and nothing
// else touched, its id exact; a move puts it at the end of its new group.
func TestChange(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	entry := oats(1, 40)
	entry["keepsake"] = map[string]any{"nested": []any{"kept"}}

	id := api.Log(march7Wire, entry)
	api.Log(march7Wire, oats(3, 10))
	api.Log(march7Wire, map[string]any{
		"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID, "grams": 5, "order": 3<<16 | 7,
	})

	if id != "9007199254740993" {
		t.Fatalf("the fake's first id is %s, which a float64 holds", id)
	}

	amount, measure, group := 55.5, int64(cronometertest.OatsCupID), 3

	err := client.Change(t.Context(), day(t, march7), id, cronometer.Change{Amount: &amount, MeasureID: &measure})
	if err != nil {
		t.Fatal(err)
	}

	changed := first(t, api)
	if changed["servingId"] != json.Number(id) || changed["grams"] != json.Number("55.5") ||
		changed["measureId"] != json.Number("12") || changed["order"] != json.Number("65537") ||
		fmt.Sprint(changed["keepsake"]) != "map[nested:[kept]]" || changed["foodId"] != json.Number("1001") {
		t.Fatalf("changed: %v", changed)
	}

	if err = client.Change(t.Context(), day(t, march7), id, cronometer.Change{Group: &group}); err != nil {
		t.Fatal(err)
	}

	if moved := first(t, api); moved["order"] != json.Number(strconv.Itoa(3<<16|8)) {
		t.Fatalf("moved to order %v, want the end of group 3", moved["order"])
	}

	sent := len(api.Requests())

	if err = client.Change(t.Context(), day(t, march7), id, cronometer.Change{Group: &group}); err != nil {
		t.Fatal(err)
	}

	if kept := first(t, api); kept["order"] != json.Number(strconv.Itoa(3<<16|8)) {
		t.Fatalf("a move to the group it is in changed its order to %v", kept["order"])
	}

	zero, eight := 0.0, 8

	for name, bad := range map[string]cronometer.Change{
		"nothing":  {},
		"amount 0": {Amount: &zero},
		"group 8":  {Group: &eight},
	} {
		if err = client.Change(t.Context(), day(t, march7), id, bad); !errors.Is(err, cronometer.ErrArgument) {
			t.Fatalf("%s: %v", name, err)
		}
	}

	if got := len(api.Requests()) - sent; got != 2 {
		t.Fatalf("%d requests, want the read and the change of the one valid call", got)
	}

	err = client.Change(t.Context(), day(t, march7), "12", cronometer.Change{Amount: &amount})
	if !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("a serving that is none: %v", err)
	}

	api.EditAnswers = "12"

	err = client.Change(t.Context(), day(t, march7), id, cronometer.Change{Amount: &amount})
	if !errors.Is(err, cronometer.ErrAnswer) {
		t.Fatalf("a change answered with another serving's id: %v", err)
	}
}

// TestRemove: the entries named are removed, sent whole with their meta as
// text; one that is no entry of the day removes nothing; a removal
// Cronometer answered and did not make is ErrAnswer.
func TestRemove(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	withMeta := oats(1, 40)
	withMeta["meta"] = map[string]any{"photo": json.Number("7")}

	first := api.Log(march7Wire, withMeta)
	second := api.Log(march7Wire, oats(2, 10))
	third := api.Log(march7Wire, oats(2, 20))
	api.Log(march7Wire, map[string]any{"type": "Note", "text": "kept"})

	err := client.Remove(t.Context(), day(t, march7), serving(first), serving("12"))
	if !errors.Is(err, cronometer.ErrArgument) || len(api.Entries(march7Wire)) != 4 {
		t.Fatalf("an id that is no serving: %v, %d entries left", err, len(api.Entries(march7Wire)))
	}

	if err = client.Remove(t.Context(), day(t, march7)); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("no id: %v", err)
	}

	if err = client.Remove(t.Context(), day(t, march7), serving(first), serving(third)); err != nil {
		t.Fatal(err)
	}

	left := api.Entries(march7Wire)
	if len(left) != 2 || left[0]["servingId"] != json.Number(second) || left[1]["type"] != "Note" {
		t.Fatalf("left: %v", left)
	}

	sent := removal(t, api)

	entry, isObject := sent[0].(map[string]any)
	if !isObject {
		t.Fatalf("the removal's first entry is %v", sent[0])
	}

	// An entry goes back as the diary gave it, its day with the zeros a
	// request does not write.
	if len(sent) != 2 || entry["meta"] != `{"photo":7}` || entry["servingId"] != json.Number(first) ||
		entry["day"] != march7 {
		t.Fatalf("the removal: %v", sent)
	}

	api.KeepOnRemove = true

	if err = client.Remove(t.Context(), day(t, march7), serving(second)); !errors.Is(err, cronometer.ErrAnswer) {
		t.Fatalf("a removal answered and not made: %v", err)
	}
}

// removal is the entries the last removal sent, after holding its request
// to the second protocol's rule.
func removal(t *testing.T, api *cronometertest.API) []any {
	t.Helper()

	var last cronometertest.Request

	for _, request := range api.Requests() {
		if request.Method == http.MethodDelete {
			last = request
		}
	}

	// The second protocol's bodies are labelled as the JSON they are, where
	// the first's are labelled as text.
	if last.Path != "/api/v3/user/4242/diary-entries" || last.Header.Get("X-Crono-Session") != "session-1" ||
		last.Header.Get("X-Crono-App-Build-Number") != "2807" ||
		last.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("the removal: %s %v", last.Path, last.Header)
	}

	return at[[]any](t, body(t, last), "diaryEntries")
}

// TestRemoveKinds: an entry of any kind is removed by its kind and its id,
// a note and a biometric with the id under the name id, which the removal
// keys them by; an id is an entry's among those of its kind alone.
func TestRemoveKinds(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	// The same id, under four kinds.
	const shared = "77"

	api.Log(march7Wire, map[string]any{"type": "Serving", "servingId": shared, "foodId": cronometertest.OatsID})
	api.Log(march7Wire, map[string]any{
		"type": "Exercise", "exerciseId": shared, "activityId": 1342, "minutes": 30, "calories": -123,
		"meta": map[string]any{},
	})
	api.Log(march7Wire, map[string]any{"type": "Note", "noteId": shared, "text": "a note", "meta": map[string]any{}})
	api.Log(march7Wire, map[string]any{
		"type": "Biometric", "biometricId": shared, "metricId": 1, "unitId": 2, "amount": 70.5,
	})

	diary, err := client.Diary(t.Context(), day(t, march7))
	if err != nil {
		t.Fatal(err)
	}

	if len(diary.Entries) != 4 {
		t.Fatalf("entries: %+v", diary.Entries)
	}

	exercise, note, biometric := diary.Entries[1], diary.Entries[2], diary.Entries[3]

	if exercise.Ref() != (cronometer.Ref{Kind: cronometer.KindExercise, ID: shared}) ||
		exercise.ActivityID != 1342 || exercise.Minutes != 30 || exercise.Burned != 123 {
		t.Fatalf("the exercise: %+v", exercise)
	}

	if note.Ref() != (cronometer.Ref{Kind: cronometer.KindNote, ID: shared}) || note.Text != "a note" {
		t.Fatalf("the note: %+v", note)
	}

	if biometric.Ref() != (cronometer.Ref{Kind: cronometer.KindBiometric, ID: shared}) ||
		biometric.MetricID != 1 || biometric.UnitID != 2 || biometric.Value != 70.5 {
		t.Fatalf("the biometric: %+v", biometric)
	}

	unknown := cronometer.Ref{Kind: "Photo", ID: shared}
	if err = client.Remove(t.Context(), day(t, march7), unknown); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("a kind the day has none of: %v", err)
	}

	if err = client.Remove(t.Context(), day(t, march7), note.Ref(), biometric.Ref()); err != nil {
		t.Fatal(err)
	}

	left := api.Entries(march7Wire)
	if len(left) != 2 || left[0]["type"] != "Serving" || left[1]["type"] != "Exercise" {
		t.Fatalf("left after the note and the biometric: %v", left)
	}

	for _, sent := range removal(t, api) {
		entry, isObject := sent.(map[string]any)
		if !isObject {
			t.Fatalf("a removal's entry is %v", sent)
		}

		_, byNote := entry["noteId"]
		_, byBiometric := entry["biometricId"]

		if entry["id"] != json.Number(shared) || byNote || byBiometric {
			t.Fatalf("a note or a biometric is removed by id: %v", entry)
		}
	}

	if err = client.Remove(t.Context(), day(t, march7), exercise.Ref()); err != nil {
		t.Fatal(err)
	}

	left = api.Entries(march7Wire)
	if len(left) != 1 || left[0]["type"] != "Serving" {
		t.Fatalf("left after the exercise: %v", left)
	}

	sent := removal(t, api)

	entry, isObject := sent[0].(map[string]any)
	if !isObject || entry["exerciseId"] != json.Number(shared) || entry["meta"] != "{}" {
		t.Fatalf("an exercise is removed whole, by its exerciseId: %v", sent)
	}

	// The removal is read back for every kind: one Cronometer answered and
	// did not make is ErrAnswer, whatever was to be removed.
	api.KeepOnRemove = true

	for kind, kept := range map[string]map[string]any{
		cronometer.KindNote:      {"type": "Note", "text": "kept"},
		cronometer.KindBiometric: {"type": "Biometric", "metricId": 1, "unitId": 1, "amount": 70},
		cronometer.KindExercise:  {"type": "Exercise", "activityId": 1342, "minutes": 5},
	} {
		named := cronometer.Ref{Kind: kind, ID: api.Log(march7Wire, kept)}

		if err = client.Remove(t.Context(), day(t, march7), named); !errors.Is(err, cronometer.ErrAnswer) {
			t.Errorf("a removal of a %s answered and not made: %v", kind, err)
		}
	}
}

// TestComplete: a day is marked complete, or not, by the rule's body.
func TestComplete(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	for _, complete := range []bool{true, false} {
		if err := client.Complete(t.Context(), day(t, march7), complete); err != nil {
			t.Fatal(err)
		}

		requests := api.Requests()

		sent := body(t, requests[len(requests)-1])
		if sent["day"] != march7Wire || sent["complete"] != complete || api.Completed[march7Wire] != complete {
			t.Fatalf("marked %t: sent %v, the API has %v", complete, sent, api.Completed)
		}
	}

	if err := client.Complete(t.Context(), cronometer.Day{}, true); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("no day: %v", err)
	}
}

// TestCopy: a day's entries are added to another, every group of it, and
// what that day has stays; a day is not copied onto itself.
func TestCopy(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	api.Log("2026-3-6", oats(1, 40))
	api.Log("2026-3-6", map[string]any{"type": "Note", "text": "copied"})
	kept := api.Log(march7Wire, oats(2, 10))

	if err := client.Copy(t.Context(), day(t, "2026-03-06"), day(t, march7)); err != nil {
		t.Fatal(err)
	}

	requests := api.Requests()

	sent := body(t, requests[len(requests)-1])
	if group, has := sent["diaryGroupNumber"]; sent["from"] != "2026-3-6" || sent["to"] != march7Wire || !has ||
		group != nil {
		t.Fatalf("sent %v", sent)
	}

	onto := api.Entries(march7Wire)
	if len(onto) != 3 || onto[0]["servingId"] != json.Number(kept) || onto[1]["grams"] != float64(40) ||
		onto[2]["text"] != "copied" || len(api.Entries("2026-3-6")) != 2 {
		t.Fatalf("the day copied onto: %v", onto)
	}

	made := len(api.Requests())

	for name, days := range map[string][2]cronometer.Day{
		"onto itself": {day(t, march7), day(t, march7)},
		"from no day": {{}, day(t, march7)},
		"onto no day": {day(t, march7), {}},
	} {
		if err := client.Copy(t.Context(), days[0], days[1]); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := len(api.Requests()); got != made {
		t.Fatalf("%d requests for copies that cannot be made", got-made)
	}
}

// TestRecent: the foods Cronometer remembers the account logging, the
// latest first where the route gives the oldest first, each with the
// serving remembered, read as a diary entry's is.
func TestRecent(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	if foods, err := client.Recent(t.Context()); err != nil || len(foods) != 0 {
		t.Fatalf("an account that logged nothing: %v %v", foods, err)
	}

	api.Recent = []cronometertest.Remembered{
		{FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Grams: 80, Count: 5},
		{FoodID: cronometertest.StewID, MeasureID: cronometertest.StewServingID, Grams: 1.5, Count: 9},
		// A measure the food no longer has: read by the food's default one.
		{FoodID: cronometertest.StewID, MeasureID: 99, Grams: 2, Count: 1},
	}

	foods, err := client.Recent(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []cronometer.Remembered{
		{
			FoodID:    cronometertest.StewID,
			Name:      "Lentil stew",
			Source:    "Custom",
			Count:     1,
			MeasureID: 99,
			Amount:    2,
			Servings:  true,
		},
		{
			FoodID: cronometertest.StewID, Name: "Lentil stew", Source: "Custom", Count: 9,
			MeasureID: cronometertest.StewServingID, Measure: "serving", Amount: 1.5, Servings: true,
		},
		{
			FoodID: cronometertest.OatsID, Name: "Rolled oats", Source: "NCCDB", Count: 5,
			MeasureID: cronometertest.OatsCupID, Measure: "cup", Amount: 80,
		},
	}
	if fmt.Sprint(foods) != fmt.Sprint(want) {
		t.Fatalf("foods: %+v, want %+v", foods, want)
	}
}

// TestNutrition: what the day's servings hold of each nutrient the account
// tracks, named from the catalogue; a day with no serving holds nothing,
// and Cronometer is not asked to score it.
func TestNutrition(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	first := api.Log(march7Wire, oats(1, 40))
	second := api.Log(march7Wire, map[string]any{
		"foodId": cronometertest.StewID, "measureId": cronometertest.StewServingID, "grams": 2, "order": 3<<16 | 1,
	})
	api.Log(march7Wire, map[string]any{"type": "Note", "name": "no serving"})

	nutrition, err := client.Nutrition(t.Context(), day(t, march7))
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]float64{}
	for _, content := range nutrition.Nutrients {
		got[fmt.Sprintf("%d %s %s", content.ID, content.Name, content.Unit)] = content.Amount
	}

	want := map[string]float64{
		"208 Energy kcal": 752, "203 Protein g": 41.2, "205 Carbs g": 107.2, "204 Fat g": 16.6, "291  ": 4,
	}
	for name, amount := range want {
		if !near(got[name], amount) {
			t.Fatalf("%s: %v, want %v (all: %v)", name, got[name], amount, got)
		}
	}

	if len(got) != len(want) || nutrition.Day.String() != march7 {
		t.Fatalf("nutrition: %+v", nutrition)
	}

	var scores cronometertest.Request

	for _, request := range api.Requests() {
		if request.Path == "/api/v2/get_nutrition_scores" {
			scores = request
		}
	}

	asked := body(t, scores)
	if fmt.Sprint(asked["servingIds"]) != fmt.Sprintf("[%s %s]", first, second) ||
		asked["startDay"] != "1900-1-1" || asked["endDay"] != "1900-1-1" || asked["supplements"] != "true" {
		t.Fatalf("the scores were asked with %v", asked)
	}

	sent := len(api.Requests())

	nutrition, err = client.Nutrition(t.Context(), day(t, "2026-03-08"))
	if err != nil || len(nutrition.Nutrients) != 0 {
		t.Fatalf("a day with no serving: %+v, %v", nutrition, err)
	}

	if got := len(api.Requests()) - sent; got != 1 {
		t.Fatalf("%d requests for a day with no serving, want the diary's alone", got)
	}
}

// TestContext: a call whose context is done sends nothing more, and its
// error is the context's.
func TestContext(t *testing.T) {
	t.Parallel()

	client, _ := connected(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := client.Search(ctx, "oats"); !errors.Is(err, context.Canceled) || classed(err) {
		t.Fatalf("got %v", err)
	}
}

// TestRedaction: credentials, and a Client that holds them, show neither
// the email nor the password, formatted, logged or marshalled.
func TestRedaction(t *testing.T) {
	t.Parallel()

	credentials := account()
	client := cronometer.New(credentials, cronometer.Options{})
	holder := struct{ inner *cronometer.Client }{client}

	var logged bytes.Buffer

	slog.New(slog.NewJSONHandler(&logged, nil)).Info("credentials", "credentials", credentials, "client", client)

	marshalled, err := json.Marshal(map[string]any{"credentials": credentials, "pointer": &credentials})
	if err != nil {
		t.Fatal(err)
	}

	shown := fmt.Sprintf("%v %+v %#v %s %q %x %d", credentials, credentials, credentials, credentials,
		credentials, credentials, credentials) +
		fmt.Sprintf("%v %+v %#v %s", client, client, *client, client) +
		fmt.Sprintf("%v %+v %#v", holder, holder, holder) +
		logged.String() + string(marshalled)

	for _, secret := range []string{cronometertest.Email, cronometertest.Password, "password", "owner"} {
		if strings.Contains(shown, secret) {
			t.Fatalf("%q shows in %s", secret, shown)
		}
	}

	if !strings.Contains(shown, "cronometer credentials") || !strings.Contains(shown, "cronometer client") {
		t.Fatalf("what is shown instead: %s", shown)
	}
}
