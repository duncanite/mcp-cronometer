// Package cronometertest is Cronometer's mobile API for tests: an HTTP
// server answering the routes this module calls, in the shapes
// docs/design.md gives, over a state the test fills in. It records what
// arrived. None of it was checked against Cronometer's servers.
package cronometertest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// The account a new API accepts.
const (
	Email    = "owner@example.com"
	Password = "a password"
	UserID   = 4242
	// Zone is the account's time zone.
	Zone = "Pacific/Auckland"
)

// The foods a new API holds: one counted in grams, one in servings.
const (
	OatsID        = 1001
	OatsGramID    = 11
	OatsCupID     = 12
	OatsNameID    = 501
	StewID        = 2002
	StewServingID = 21
)

// The activities a new API knows: two of the current catalogue, one of the
// older.
const (
	TreadmillID = 1342
	CyclingID   = 1350
	WalkingID   = 12
)

// The metrics a new API knows, and their units.
const (
	WeightID    = 1
	KilogramsID = 1
	PoundsID    = 2
	BodyFatID   = 8
	PercentID   = 13
)

// The nutrients of a new API's catalogue.
const (
	Energy  = 208
	Protein = 203
	Carbs   = 205
	Fat     = 204
	Fiber   = 291
)

const (
	maxBody  = 1 << 20
	resultOK = "SUCCESS"
	// What a day written as a number has its year and its month multiplied by.
	perYear       = 10000
	perMonth      = 100
	resultFailure = "FAILURE"
	// newNote is the id a form gives a note that is not yet one.
	newNote       = "0"
	groupShift    = 16
	percent       = 100
	recipe        = "Recipe"
	kindServing   = "Serving"
	kindExercise  = "Exercise"
	kindNote      = "Note"
	kindBiometric = "Biometric"
	energyTarget  = 2000
	// firstServing is past what a float64 holds exactly, as an id may be.
	firstServing = 9007199254740993
	// The first ids the API gives a food the account makes, and a measure of one.
	firstFood    = 81460655
	firstMeasure = 900
	sourceCustom = "Custom"
	// The progress of a list of ingredients being read, and of one read.
	importStarted = 10
	importDone    = 100
)

// Request is one request as it arrived.
type Request struct {
	Method string
	Path   string
	Header http.Header
	// Body is the body as sent.
	Body []byte
	// Form is the fields of a body that is a form, in the order sent.
	Form [][2]string
}

// Measure is one measure of a Food.
type Measure struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Type   string  `json:"type"`
	Amount float64 `json:"amount"`
	Value  float64 `json:"value"`
}

// Activity is an activity the API knows.
type Activity struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Remembered is a food the API remembers the account logging: the serving
// of it, and how the food ranks.
type Remembered struct {
	FoodID    int64
	MeasureID int64
	Grams     float64
	Count     int64
}

// Target is what the account aims at of a nutrient, as the API keeps it.
type Target struct {
	ID      int64    `json:"id"`
	Min     *float64 `json:"min"`
	Max     *float64 `json:"max"`
	Visible bool     `json:"vis"`
	Custom  bool     `json:"custom"`
}

// ImportJob is the id the API gives the reading of a list of ingredients.
const ImportJob = "69326e05-6f0e-4227-bd13-7a21e0fee9d6"

// Import is how the API reads a list of ingredients, which it does in its
// own time: it answers that it is reading for as many times as it is asked
// to, then with what it read, or that it is done and read nothing.
type Import struct {
	// Reading is how many answers say the list is still being read.
	Reading int
	// Read is what the list is read as, the result as the API writes it;
	// nil is nothing read.
	Read map[string]any
	// Failed, when it is not empty, is what the API says in place of
	// reading.
	Failed string
	// Text is the ingredients the API was last given.
	Text string
}

// Food is a food the API knows. Its nutrients are for 100 grams, or for
// one serving under a measure of type Recipe.
type Food struct {
	ID               int64
	Name             string
	Source           string
	DefaultMeasureID int64
	Measures         []Measure
	Nutrients        map[int64]float64
	// TranslationID is the id of the food's name; zero for a food that is
	// given with no name of that kind.
	TranslationID int64
}

// API is the fake. A test sets its exported fields between requests; the
// server holds its own lock around them.
type API struct {
	*httptest.Server

	mu sync.Mutex
	// Zone is the account's time zone as the login route gives it; empty is
	// an account that has none.
	Zone string
	// SecondFactor is whether the account asks for a second factor.
	SecondFactor bool
	// Foods is the foods the API knows, by id.
	Foods map[int64]Food
	// Prefs is the account's preferences, the groups' names among them.
	Prefs map[string]any
	// KeepOnRemove has the removal route answer a success and remove
	// nothing.
	KeepOnRemove bool
	// Status, when it is not zero, is the status every route answers with.
	Status int
	// EditAnswers, when it is not empty, is the id the route that changes a
	// serving answers with, in place of the serving's.
	EditAnswers string
	// NoteAnswers, when it is not empty, is the id the route that changes a
	// note answers with, in place of the note's.
	NoteAnswers string

	// Older is the older of the API's two catalogues of activities, in the
	// order it gives them.
	Older []Activity
	// Recent is the foods the API remembers the account logging, in the
	// order it gives them: the oldest first.
	Recent []Remembered
	// Fail, when it is not nil, is asked of every request, and has the API
	// answer the ones it says to with a 502. It is called with the API's
	// own lock held.
	Fail func(path string) bool
	// Custom is the foods the account made, whole, as the API keeps them.
	Custom map[int64]map[string]any
	// FoodAnswers, when it is not zero, is the id the route that makes and
	// changes a food answers with, in place of the food's.
	FoodAnswers int64
	// Targets is the account's targets, in the order the API gives them.
	Targets []Target
	// PrefRefused, when it is not empty, is the preference the API refuses
	// to set.
	PrefRefused string
	// SettingAnswers, when it is not empty, is the result the API answers
	// with when it sets a preference or a target, in place of its success.
	SettingAnswers string
	// PrefsAsNumbers has the API keep a preference that is a number as one,
	// and give 150 where it was sent "150.0".
	PrefsAsNumbers bool
	// PrefTakenAndRefused, when it is not empty, is the preference the API
	// sets and answers that it did not, once.
	PrefTakenAndRefused string
	// PrefRefusedOnce is the preference the API refuses to set, once.
	PrefRefusedOnce string
	// Forgetful has the API answer that it set a preference, or a target,
	// and keep what it had.
	Forgetful bool
	// Import is what the API reads a list of ingredients as; see Import.
	Import Import
	// DeletionAnswers, when it is not nil, is what the route that deletes a
	// food answers, in place of its success; the food is deleted all the
	// same.
	DeletionAnswers map[string]any
	// ForgetRefused has the route that forgets foods refuse.
	ForgetRefused bool
	// Completed is the days marked complete, written as the API writes them.
	Completed map[string]bool

	token string
	// forgetAt is the method whose next request the session is forgotten
	// before.
	forgetAt string
	// refuseOnce is the status the next request that is no login is
	// answered with, once.
	refuseOnce int
	// redirects is where the requests of a method are sent on to.
	redirects   map[string]string
	logins      int
	next        int64
	nextFood    int64
	nextMeasure int64
	days        map[string][]map[string]any
	requests    []Request
	// zoneWritten is the time zone a login asked the account to take.
	zoneWritten string
}

// New is an API started, holding the account, its two foods and an empty
// diary.
func New() *API {
	api := &API{
		Zone: Zone,
		Foods: map[int64]Food{
			OatsID: {
				ID:               OatsID,
				Name:             "Rolled oats",
				Source:           "NCCDB",
				DefaultMeasureID: OatsCupID,
				TranslationID:    OatsNameID,
				Measures: []Measure{
					{ID: OatsGramID, Name: "g", Type: "Weight", Amount: 1, Value: 1},
					{ID: OatsCupID, Name: "cup", Type: "Weight", Amount: 1, Value: 80},
				},
				Nutrients: map[int64]float64{Energy: 380, Protein: 13, Carbs: 68, Fat: 6.5, Fiber: 10},
			},
			StewID: {
				ID: StewID, Name: "Lentil stew", Source: "Custom", DefaultMeasureID: StewServingID,
				Measures:  []Measure{{ID: StewServingID, Name: "serving", Type: recipe, Amount: 1, Value: 1}},
				Nutrients: map[int64]float64{Energy: 300, Protein: 18, Carbs: 40, Fat: 7},
			},
		},
		Prefs:       map[string]any{},
		Older:       []Activity{{ID: WalkingID, Name: "Walking 3.0 mph, moderate"}},
		next:        firstServing,
		Custom:      map[int64]map[string]any{},
		nextFood:    firstFood,
		nextMeasure: firstMeasure,
		days:        map[string][]map[string]any{},
	}
	api.Server = httptest.NewServer(http.HandlerFunc(api.serve))

	return api
}

// Requests is every request that arrived, in order.
func (a *API) Requests() []Request {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]Request(nil), a.requests...)
}

// Logins is how many times the login route was called.
func (a *API) Logins() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.logins
}

// Expire has the API forget the session it gave.
func (a *API) Expire() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.token = ""
}

// ExpireBefore has the API forget the session it gave when the next
// request of that method arrives, before answering it.
func (a *API) ExpireBefore(method string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.forgetAt = method
}

// RefuseOnce has the API answer the next request that is no login with
// that status, once, and keep the session it gave.
func (a *API) RefuseOnce(status int) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.refuseOnce = status
}

// RedirectTo has the API answer every request of that method with a 307 to
// the same path at another base URL.
func (a *API) RedirectTo(method, base string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.redirects == nil {
		a.redirects = map[string]string{}
	}

	a.redirects[method] = base
}

// ZoneWritten is the time zone a login asked the account to take; empty
// when none did.
func (a *API) ZoneWritten() string {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.zoneWritten
}

// Log puts an entry in the diary of a day, written as the API writes it
// (2026-1-2), and returns the entry's id: the one it came with, under the
// field its type has its id in, or the one the API gave it.
func (a *API) Log(day string, entry map[string]any) string {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.put(day, entry)
}

// Entries is the diary of a day, written as the API writes it.
func (a *API) Entries(day string) []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]map[string]any(nil), a.days[day]...)
}

func (a *API) put(day string, entry map[string]any) string {
	entry["day"] = day

	if entry["type"] == nil {
		entry["type"] = kindServing
	}

	key := idFields[field[string](entry, "type")]
	if key == "" {
		a.days[day] = append(a.days[day], entry)

		return ""
	}

	// An entry sent under the id 0 is one that has none yet.
	given := text(entry[key])
	if given == "" || given == "0" {
		given = strconv.FormatInt(a.next, 10)
		a.next++
	}

	entry[key] = json.Number(given)
	a.days[day] = append(a.days[day], entry)

	return given
}

// idFields is the field an entry of each type has its id in.
//
//nolint:gochecknoglobals // a table that nothing writes
var idFields = map[string]string{
	kindServing:   "servingId",
	kindExercise:  "exerciseId",
	kindNote:      "noteId",
	kindBiometric: "biometricId",
}

// text is an id of a decoded body, or of an entry a test logged, as it is
// written; empty for anything that is no id.
func text(value any) string {
	switch written := value.(type) {
	case json.Number:
		return written.String()
	case string:
		return written
	case int:
		return strconv.Itoa(written)
	case int64:
		return strconv.FormatInt(written, 10)
	}

	return ""
}

func (a *API) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, maxBody))

	a.mu.Lock()
	defer a.mu.Unlock()

	a.requests = append(a.requests, Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: raw})

	if a.down(w, r.URL.Path) {
		return
	}

	if a.forgetAt == r.Method {
		a.token, a.forgetAt = "", ""
	}

	if base, redirected := a.redirects[r.Method]; redirected {
		// #nosec G710 -- the fake redirects where its test says: the redirect is the case
		http.Redirect(w, r, base+r.URL.Path, http.StatusTemporaryRedirect)

		return
	}

	if a.refuseOnce != 0 && r.URL.Path != "/api/v2/login" {
		w.WriteHeader(a.refuseOnce)
		a.refuseOnce = 0

		return
	}

	if r.Method == http.MethodPost && r.URL.Path == "/photoupload" {
		a.upload(w, r, raw)

		return
	}

	body := map[string]any{}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	if decoder.Decode(&body) != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v3/user/") {
		a.remove(w, r, body)

		return
	}

	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)

		return
	}

	if r.URL.Path == "/api/v2/login" {
		a.login(w, body)

		return
	}

	if auth := field[map[string]any](body, "auth"); a.token == "" || auth["token"] != a.token {
		answer(w, map[string]any{"result": "FAIL", "error": "Token Authorization failed"})

		return
	}

	route, known := map[string]func(map[string]any) map[string]any{
		"/api/v2/find_food":                   a.findFood,
		"/api/v2/get_foods":                   a.getFoods,
		"/api/v2/get_nutrients":               a.getNutrients,
		"/api/v2/get_profile":                 a.getProfile,
		"/api/v2/get_diary":                   a.getDiary,
		"/api/v2/add_serving":                 a.addServing,
		"/api/v2/edit_serving":                a.editServing,
		"/api/v2/get_nutrition_scores":        a.getScores,
		"/api/v2/set_complete":                a.setComplete,
		"/api/v2/get_activity_forest":         a.getActivityForest,
		"/api/v2/all_legacy_activities":       a.getLegacyActivities,
		"/api/v2/add_exercise":                a.addExercise,
		"/api/v2/get_metrics":                 a.getMetrics,
		"/api/v2/get_biometrics":              a.getBiometrics,
		"/api/v2/add_biometric":               a.addBiometric,
		"/api/v2/get_recent_foods":            a.getRecentFoods,
		"/api/v2/get_food":                    a.getFood,
		"/api/v2/add_food":                    a.addFood,
		"/api/v2/del_food":                    a.delFood,
		"/api/v2/delete_recent_foods":         a.deleteRecentFoods,
		"/api/v2/import_recipe":               a.importRecipe,
		"/api/v2/poll_async_result":           a.pollAsyncResult,
		"/api/v2/set_pref":                    a.setPref,
		"/api/v2/get_targets":                 a.getTargets,
		"/api/v2/edit_target":                 a.editTarget,
		"/api/v2/get_macro_schedules":         a.getMacroSchedules,
		"/api/v2/get_macro_target_templates":  a.getMacroTemplates,
		"/api/v2/get_fasting_with_date_range": a.getFasts,
		"/api/v2/get_fasting_stats":           a.getFastingStats,
		"/api/v2/copy":                        a.copyDay,
	}[r.URL.Path]
	if !known {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	answer(w, route(body))
}

// upload is the route a note is written through: a form, the session in
// its sessionKey field, a new note under the id 0. It says a session it
// does not know as the other routes do, but for the word of its result.
func (a *API) upload(w http.ResponseWriter, r *http.Request, raw []byte) {
	fields, isForm := a.form(r, raw)

	switch {
	case !isForm:
		w.WriteHeader(http.StatusBadRequest)
	case a.token == "" || fields["sessionKey"] != a.token:
		answer(w, map[string]any{"result": resultFailure, "error": "Token Authorization failed"})
	case fields["action"] != "diaryImage" || fields["noteText"] == "":
		answer(w, map[string]any{"result": resultFailure, "error": "Upload failed"})
	default:
		note := a.note(fields)

		switch {
		case note == nil:
			answer(w, map[string]any{"result": resultFailure, "error": "No such note"})
		case a.NoteAnswers != "" && fields["noteId"] != newNote:
			answer(w, map[string]any{"noteId": json.Number(a.NoteAnswers)})
		default:
			answer(w, note)
		}
	}
}

// form is the fields of a request that is a form, which it records in the
// order they were sent.
func (a *API) form(r *http.Request, raw []byte) (map[string]string, bool) {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, false
	}

	fields := map[string]string{}
	sent := &a.requests[len(a.requests)-1]
	parts := multipart.NewReader(bytes.NewReader(raw), params["boundary"])

	for {
		part, partErr := parts.NextPart()
		if partErr != nil {
			return fields, errors.Is(partErr, io.EOF)
		}

		value, _ := io.ReadAll(io.LimitReader(part, maxBody))
		fields[part.FormName()] = string(value)
		sent.Form = append(sent.Form, [2]string{part.FormName(), string(value)})
	}
}

// note is the note a form writes, as the diary keeps it: a new one, or the
// one of that id on that day with the form's text. Nil when the day has no
// such note. A note keeps the time and the offset its form has, and no
// other.
func (a *API) note(fields map[string]string) map[string]any {
	// A new note's day is written as a request writes one; a changed
	// note's as the diary gave it.
	day := asked(fields["day"])

	var note map[string]any

	if fields["noteId"] == newNote {
		note = map[string]any{"type": kindNote, "meta": map[string]any{}}
		a.put(day, note)
	}

	for _, logged := range a.days[day] {
		if logged["type"] == kindNote && text(logged["noteId"]) == fields["noteId"] {
			note = logged
		}
	}

	if note == nil {
		return nil
	}

	note["text"] = fields["noteText"]
	note["order"], _ = strconv.ParseInt(fields["order"], 10, 64)

	delete(note, "time")
	delete(note, "offset")

	if fields["time"] != "" {
		note["time"] = fields["time"]
	}

	if offset, err := strconv.Atoi(fields["offset"]); err == nil {
		note["offset"] = offset
	}

	return note
}

// down answers a request with the status a test set for every route, or
// for this one, and says whether it did.
func (a *API) down(w http.ResponseWriter, path string) bool {
	switch {
	case a.Status != 0:
		w.WriteHeader(a.Status)
	case a.Fail != nil && a.Fail(path):
		w.WriteHeader(http.StatusBadGateway)
	default:
		return false
	}

	return true
}

func answer(w http.ResponseWriter, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(reason string) map[string]any {
	return map[string]any{"result": "FAIL", "error": reason}
}

func (a *API) login(w http.ResponseWriter, body map[string]any) {
	a.logins++

	if zone, written := body["timezone"].(string); written {
		a.zoneWritten = zone
	}

	switch {
	case body["email"] != Email || body["password"] != Password:
		answer(w, refuse("Invalid email or password"))
	case a.SecondFactor && body["userCode"] == nil:
		answer(w, refuse("TOTP_CODE_REQUIRED"))
	default:
		a.token = fmt.Sprintf("session-%d", a.logins)

		granted := map[string]any{"result": resultOK, "id": UserID, "sessionKey": a.token, "timezone": nil}
		if a.Zone != "" {
			granted["timezone"] = a.Zone
		}

		answer(w, granted)
	}
}

func (a *API) findFood(body map[string]any) map[string]any {
	query := field[string](body, "query")
	found := []map[string]any{}

	for _, id := range []int64{OatsID, StewID} {
		food, ok := a.Foods[id]
		if !ok || !strings.Contains(strings.ToLower(food.Name), strings.ToLower(query)) {
			continue
		}

		found = append(found, map[string]any{
			"id": food.ID, "name": food.Name, "source": food.Source,
			"measureId": food.DefaultMeasureID, "measureDisplayName": food.Measures[0].Name,
		})
	}

	for _, own := range slices.Sorted(maps.Keys(a.Custom)) {
		made := a.Custom[own]
		if made["retired"] == true ||
			!strings.Contains(strings.ToLower(field[string](made, "name")), strings.ToLower(query)) {
			continue
		}

		found = append(found, map[string]any{
			"id": own, "name": made["name"], "source": sourceCustom,
			"measureId": made["defaultMeasureId"], "measureDisplayName": "serving",
		})
	}

	return map[string]any{"result": resultOK, "foods": found}
}

func (a *API) getFoods(body map[string]any) map[string]any {
	ids := field[[]any](body, "ids")
	foods := []map[string]any{}

	for _, asked := range ids {
		if made, isCustom := a.Custom[integer(asked)]; isCustom {
			foods = append(foods, made)

			continue
		}

		food, ok := a.Foods[integer(asked)]
		if !ok {
			continue
		}

		foods = append(foods, written(food))
	}

	return map[string]any{"result": resultOK, "foods": foods}
}

// getFood is one food whole, with what the API says beside it of what
// changed, which is no part of the food.
func (a *API) getFood(body map[string]any) map[string]any {
	asked := integer(body["id"])

	food, known := a.Custom[asked]
	if !known {
		listed, isListed := a.Foods[asked]
		if !isListed {
			return refuse("No such food")
		}

		food = written(listed)
	}

	whole := maps.Clone(food)
	whole["messages"] = []map[string]any{{"id": 1, "type": "FOOD_CHANGED", "text": `{"id":1,"type":"ADD"}`}}

	return whole
}

// delFood retires a food the account made, or deletes it and with it
// every diary entry that has it.
func (a *API) delFood(body map[string]any) map[string]any {
	asked := integer(body["id"])

	food, known := a.Custom[asked]
	if !known {
		return refuse("No such food")
	}

	done := map[string]any{"result": resultOK}
	if a.DeletionAnswers != nil {
		done = a.DeletionAnswers
	}

	if body["retire"] == true {
		food["retired"] = true

		return done
	}

	delete(a.Custom, asked)

	for day, entries := range a.days {
		a.days[day] = slices.DeleteFunc(entries, func(entry map[string]any) bool {
			return integer(entry["foodId"]) == asked
		})
	}

	return done
}

func (a *API) deleteRecentFoods(body map[string]any) map[string]any {
	if a.ForgetRefused {
		return refuse("Not now")
	}

	for _, forgotten := range field[[]any](body, "servingFoodIds") {
		a.Recent = slices.DeleteFunc(a.Recent, func(remembered Remembered) bool {
			return remembered.FoodID == integer(forgotten)
		})
	}

	return map[string]any{"result": resultOK}
}

// importRecipe starts the reading of a list of ingredients.
func (a *API) importRecipe(body map[string]any) map[string]any {
	if body["url"] != "" || body["enable_async"] != true {
		return refuse("Not an import of a text")
	}

	a.Import.Text = field[string](body, "ingredients")

	return a.importing()
}

// pollAsyncResult is where the reading of a list of ingredients is.
func (a *API) pollAsyncResult(body map[string]any) map[string]any {
	if body["futureId"] != ImportJob || body["resultType"] != "recipe" {
		return map[string]any{"isError": true, "message": "No such job", "messages": []any{}}
	}

	return a.importing()
}

// importing is one answer of the reading of a list of ingredients.
func (a *API) importing() map[string]any {
	job := map[string]any{
		"id": ImportJob, "isError": false, "progress": importStarted, "messages": []any{},
		"message": "Searching our database for the ingredients...", "userId": UserID,
	}

	switch {
	case a.Import.Failed != "":
		job["isError"], job["message"] = true, a.Import.Failed
	case a.Import.Reading > 0:
		a.Import.Reading--
	default:
		job["progress"], job["message"] = importDone, "Finishing Up"

		if a.Import.Read != nil {
			job["result"] = a.Import.Read
		}
	}

	return job
}

// setPref sets a preference, which the API keeps as the text it is sent.
func (a *API) setPref(body map[string]any) map[string]any {
	key, isKey := body["key"].(string)
	value, isValue := body["val"].(string)

	switch {
	case !isKey || !isValue:
		return refuse("Not a preference")
	case key == a.PrefRefused:
		return refuse("Not that one")
	case key == a.PrefRefusedOnce:
		a.PrefRefusedOnce = ""

		return refuse("Not this time")
	case key == a.PrefTakenAndRefused:
		a.PrefTakenAndRefused = ""
		a.Prefs[key] = value

		return refuse("Not taken")
	case a.Forgetful:
	case a.PrefsAsNumbers:
		a.Prefs[key] = json.Number(strings.TrimSuffix(value, ".0"))
	default:
		a.Prefs[key] = value
	}

	return map[string]any{"result": a.set(), "messages": []any{}}
}

// set is the result the API answers with when it set something.
func (a *API) set() string {
	if a.SettingAnswers != "" {
		return a.SettingAnswers
	}

	return resultOK
}

func (a *API) getTargets(map[string]any) map[string]any {
	targets := a.Targets
	if targets == nil {
		targets = []Target{}
	}

	return map[string]any{"result": resultOK, "targets": targets}
}

// editTarget takes the place of a nutrient's target, whole: a bound left
// out, or null, is one the target no longer has. The target's custom comes
// under the name cus.
func (a *API) editTarget(body map[string]any) map[string]any {
	visible, isBool := body["vis"].(bool)
	custom, isCustom := body["cus"].(bool)

	if !isBool || !isCustom {
		return refuse("Not a target")
	}

	bound := func(key string) *float64 {
		if body[key] == nil {
			return nil
		}

		value := float(body[key])

		return &value
	}

	target := Target{ID: integer(body["id"]), Min: bound("min"), Max: bound("max"), Visible: visible, Custom: custom}

	if a.Forgetful {
		return map[string]any{"result": a.set()}
	}

	for index, kept := range a.Targets {
		if kept.ID == target.ID {
			a.Targets[index] = target

			return map[string]any{"result": a.set()}
		}
	}

	a.Targets = append(a.Targets, target)

	return map[string]any{"result": a.set()}
}

func (*API) getMacroSchedules(map[string]any) map[string]any {
	return map[string]any{"result": resultOK, "schedules": []map[string]any{{"dayOfWeek": 1, "templateId": 7}}}
}

func (*API) getMacroTemplates(map[string]any) map[string]any {
	// An id past what a float holds exactly, as Cronometer's may be.
	return map[string]any{"result": resultOK, "templates": []map[string]any{
		{"id": json.Number("9007199254740993"), "name": "Rest day"},
	}}
}

// getFasts answers the days it was asked for, among its fasts.
func (*API) getFasts(body map[string]any) map[string]any {
	return map[string]any{"result": resultOK, "fasts": []map[string]any{
		{"start": body["start"], "end": body["end"], "status": "COMPLETED", "hours": 16.5},
	}}
}

func (*API) getFastingStats(map[string]any) map[string]any {
	return map[string]any{"result": resultOK, "longestFastHours": 18.25, "completedFasts": 12}
}

// quantityLed is a measure's name that starts with how many it is.
var quantityLed = regexp.MustCompile(`^\s*(\d+(?:\.\d+)?)\s+(\S.*)$`)

// addFood makes a food of the account, under the id 0, or takes the place
// of the one it has under that id. It takes how many a new measure is off
// the front of its name, and no other measure's.
func (a *API) addFood(body map[string]any) map[string]any {
	food := field[map[string]any](body, "data")
	if _, said := food["messages"]; said || food == nil {
		return refuse("Not a food")
	}

	kept := integer(food["id"])

	if _, known := a.Custom[kept]; kept != 0 && !known {
		return refuse("No such food")
	}

	for _, given := range field[[]any](food, "measures") {
		measure, isObject := given.(map[string]any)
		if !isObject || integer(measure["id"]) != 0 {
			continue
		}

		measure["id"] = a.nextMeasure
		a.nextMeasure++

		if parts := quantityLed.FindStringSubmatch(field[string](measure, "name")); parts != nil {
			measure["amount"], measure["name"] = json.Number(parts[1]), parts[2]
		}

		if integer(food["defaultMeasureId"]) == 0 {
			food["defaultMeasureId"] = measure["id"]
		}
	}

	if kept == 0 {
		kept = a.nextFood
		a.nextFood++

		food["id"], food["source"], food["owner"], food["retired"] = kept, sourceCustom, UserID, false
		food["translations"] = []any{
			map[string]any{"translationId": 1, "name": food["name"], "languageCode": "en"},
		}
	}

	a.Custom[kept] = food

	if a.FoodAnswers != 0 {
		kept = a.FoodAnswers
	}

	return map[string]any{"result": resultOK, "id": kept}
}

// written is a food as the API writes one.
func written(food Food) map[string]any {
	nutrients := []map[string]any{}

	for _, nutrient := range []int64{Energy, Protein, Carbs, Fat, Fiber} {
		if amount, has := food.Nutrients[nutrient]; has {
			nutrients = append(nutrients, map[string]any{"id": nutrient, "amount": amount})
		}
	}

	whole := map[string]any{
		"id": food.ID, "name": food.Name, "source": food.Source,
		"defaultMeasureId": food.DefaultMeasureID, "measures": food.Measures, "nutrients": nutrients,
	}

	if food.TranslationID != 0 {
		whole["translations"] = []map[string]any{{"translationId": food.TranslationID, "name": food.Name}}
	}

	return whole
}

func (a *API) getRecentFoods(map[string]any) map[string]any {
	rows := []map[string]any{}

	for _, remembered := range a.Recent {
		food, known := a.Foods[remembered.FoodID]
		if !known {
			continue
		}

		rows = append(rows, map[string]any{
			"count": remembered.Count,
			"food":  written(food),
			"serving": map[string]any{
				"foodId": remembered.FoodID, "measureId": remembered.MeasureID, "grams": remembered.Grams,
				"translationId": 0, "day": "2026-03-01", "time": "12:30:00", "order": 131073, "userId": UserID,
			},
		})
	}

	return map[string]any{"result": resultOK, "servings": rows, "messages": []any{}}
}

func (*API) getNutrients(map[string]any) map[string]any {
	return map[string]any{"result": resultOK, "nutrients": []map[string]any{
		{"id": Energy, "name": "Energy", "unit": "kcal", "category": "General"},
		{"id": Protein, "name": "Protein", "unit": "g", "category": "Protein"},
		{"id": Carbs, "name": "Carbs", "unit": "g", "category": "Carbohydrates"},
		{"id": Fat, "name": "Fat", "unit": "g", "category": "Lipids"},
	}}
}

func (a *API) getProfile(map[string]any) map[string]any {
	prefs := []map[string]any{}
	for key, value := range a.Prefs {
		prefs = append(prefs, map[string]any{key: value})
	}

	return map[string]any{"result": resultOK, "prefs": prefs}
}

// getDiary is a day's entries, each with its day written as an answer
// writes one, 2026-03-07, where the request wrote 2026-3-7.
func (a *API) getDiary(body map[string]any) map[string]any {
	day := field[string](body, "day")
	entries := []map[string]any{}

	for _, logged := range a.days[day] {
		entry := maps.Clone(logged)
		entry["day"] = answered(day)
		entries = append(entries, entry)
	}

	return map[string]any{
		"result": resultOK,
		"diary":  entries,
		"summary": map[string]any{
			"macros":   map[string]any{"energy": energyTarget},
			"consumed": map[string]any{"total": a.consumed(a.days[day])[Energy]},
		},
	}
}

func (a *API) addServing(body map[string]any) map[string]any {
	serving := field[map[string]any](body, "serving")
	day := field[string](serving, "day")

	_, listed := a.Foods[integer(serving["foodId"])]
	_, made := a.Custom[integer(serving["foodId"])]

	if !listed && !made {
		return refuse("No such food")
	}

	return map[string]any{"result": resultOK, "id": json.Number(a.put(day, serving))}
}

func (a *API) editServing(body map[string]any) map[string]any {
	serving := field[map[string]any](body, "serving")
	day := asked(field[string](serving, "day"))

	for i, entry := range a.days[day] {
		if entry["servingId"] == serving["servingId"] && entry["servingId"] != nil {
			a.days[day][i] = serving

			if a.EditAnswers != "" {
				return map[string]any{"result": resultOK, "id": json.Number(a.EditAnswers)}
			}

			return map[string]any{"result": resultOK, "id": serving["servingId"]}
		}
	}

	return refuse("No such serving")
}

func (a *API) getScores(body map[string]any) map[string]any {
	ids := field[[]any](body, "servingIds")
	scored := []map[string]any{}

	for _, entries := range a.days {
		for _, entry := range entries {
			for _, id := range ids {
				if entry["servingId"] == id {
					scored = append(scored, entry)
				}
			}
		}
	}

	components := []map[string]any{}

	consumed := a.consumed(scored)
	for _, nutrient := range []int64{Energy, Protein, Carbs, Fat, Fiber} {
		if amount, has := consumed[nutrient]; has {
			components = append(components, map[string]any{"nutrientId": nutrient, "amount": amount})
		}
	}

	return map[string]any{"result": resultOK, "scores": []map[string]any{
		{"title": "Vitamins", "components": []map[string]any{}},
		{"title": "All Targets", "components": components},
	}}
}

func (a *API) setComplete(body map[string]any) map[string]any {
	complete, isBool := body["complete"].(bool)
	if !isBool {
		return refuse("No completeness")
	}

	if a.Completed == nil {
		a.Completed = map[string]bool{}
	}

	a.Completed[field[string](body, "day")] = complete

	return map[string]any{"result": resultOK}
}

// copyDay adds to a day the entries of another, each under a new id.
func (a *API) copyDay(body map[string]any) map[string]any {
	from, onto := field[string](body, "from"), field[string](body, "to")

	if _, every := body["diaryGroupNumber"]; !every || body["diaryGroupNumber"] != nil {
		return refuse("One group is not every group")
	}

	for _, entry := range append([]map[string]any(nil), a.days[from]...) {
		copied := maps.Clone(entry)
		delete(copied, idFields[field[string](copied, "type")])
		a.put(onto, copied)
	}

	return map[string]any{"result": resultOK}
}

func (*API) getActivityForest(map[string]any) map[string]any {
	return map[string]any{"result": resultOK, "groupsMap": map[string]any{}, "activitiesMap": map[string]any{
		"1350": map[string]any{"id": CyclingID, "name": "General Cycling", "calories": 0},
		"1342": map[string]any{"id": TreadmillID, "name": "Treadmill Walking", "calories": 0},
	}}
}

func (a *API) getLegacyActivities(map[string]any) map[string]any {
	return map[string]any{"result": resultOK, "activities": a.Older}
}

// addExercise takes an exercise of an activity it knows, with the weight
// of who did it.
func (a *API) addExercise(body map[string]any) map[string]any {
	exercise := field[map[string]any](body, "exercise")

	activity := integer(exercise["activityId"])
	if activity != TreadmillID && activity != CyclingID &&
		!slices.ContainsFunc(a.Older, func(older Activity) bool { return older.ID == activity }) {
		return refuse("No such activity")
	}

	if float(exercise["weight"]) <= 0 {
		return refuse("No weight")
	}

	return map[string]any{"result": resultOK, "id": json.Number(a.put(field[string](exercise, "day"), exercise))}
}

func (*API) getMetrics(map[string]any) map[string]any {
	return map[string]any{"result": resultOK, "metrics": []map[string]any{
		{"id": WeightID, "name": "Weight", "legacy": false, "units": []map[string]any{
			{"id": KilogramsID, "name": "kg"}, {"id": PoundsID, "name": "lbs"},
		}},
		{"id": BodyFatID, "name": "Body Fat", "legacy": false, "units": []map[string]any{
			{"id": PercentID, "name": "%"},
		}},
	}}
}

// getBiometrics is a metric's readings from a day to another: one a day,
// the average of that day's, the day written with its zeros. The readings
// are given as they were recorded, in whatever unit is asked.
func (a *API) getBiometrics(body map[string]any) map[string]any {
	from, until := dayNumber(field[string](body, "start")), dayNumber(field[string](body, "end"))
	readings := []map[string]any{}

	days := slices.Collect(maps.Keys(a.days))
	slices.SortFunc(days, func(one, other string) int { return dayNumber(one) - dayNumber(other) })

	for _, day := range days {
		number := dayNumber(day)

		var sum, count float64

		for _, entry := range a.days[day] {
			if entry["type"] == kindBiometric && integer(entry["metricId"]) == integer(body["metricId"]) {
				sum += float(entry["amount"])
				count++
			}
		}

		if count == 0 || number < from || number > until {
			continue
		}

		readings = append(readings, map[string]any{
			"day":   fmt.Sprintf("%04d-%02d-%02d", number/perYear, number/perMonth%perMonth, number%perMonth),
			"value": sum / count,
		})
	}

	return map[string]any{"result": resultOK, "data": readings}
}

// dayNumber is a day written as the API writes one in a request, 2026-3-7,
// as a number that orders it: 20260307. Zero for what is no day.
func dayNumber(day string) int {
	var year, month, date int

	if _, err := fmt.Sscanf(day, "%d-%d-%d", &year, &month, &date); err != nil {
		return 0
	}

	return year*perYear + month*perMonth + date
}

func (a *API) addBiometric(body map[string]any) map[string]any {
	biometric := field[map[string]any](body, "biometric")

	if metric := integer(biometric["metricId"]); metric != WeightID && metric != BodyFatID {
		return refuse("No such metric")
	}

	return map[string]any{"result": resultOK, "id": json.Number(a.put(field[string](biometric, "day"), biometric))}
}

// consumed is what the servings among entries hold, by nutrient.
func (a *API) consumed(entries []map[string]any) map[int64]float64 {
	total := map[int64]float64{}

	for _, entry := range entries {
		food, ok := a.Foods[integer(entry["foodId"])]
		if !ok || entry["type"] != kindServing {
			continue
		}

		grams := float(entry["grams"])
		scale := grams / percent

		for _, measure := range food.Measures {
			if measure.ID == integer(entry["measureId"]) && measure.Type == recipe {
				scale = grams
			}
		}

		for nutrient, amount := range food.Nutrients {
			total[nutrient] += amount * scale
		}
	}

	return total
}

// remove is the second protocol's one route: the session in a header, the
// entries whole in the body, an entry's meta as text, and a note's or a
// biometric's id under the name id. One that names its id otherwise is
// answered as a success and stays.
func (a *API) remove(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if a.token == "" || r.Header.Get("X-Crono-Session") != a.token {
		w.WriteHeader(http.StatusUnauthorized)

		return
	}

	if r.URL.Path != fmt.Sprintf("/api/v3/user/%d/diary-entries", UserID) {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	for _, given := range field[[]any](body, "diaryEntries") {
		entry, isObject := given.(map[string]any)
		_, isText := entry["meta"].(string)

		if !isObject || entry["meta"] != nil && !isText {
			http.Error(w, "Not able to deserialize data provided", http.StatusBadRequest)

			return
		}

		day := asked(field[string](entry, "day"))

		if a.KeepOnRemove {
			continue
		}

		a.drop(day, entry)
	}

	w.WriteHeader(http.StatusNoContent)
}

// drop takes out of a day the entry a removal names: by the field its type
// has its id in, and a note or a biometric by id alone.
func (a *API) drop(day string, entry map[string]any) {
	kind := field[string](entry, "type")

	named := text(entry[idFields[kind]])
	if kind == kindNote || kind == kindBiometric {
		named = text(entry["id"])
	}

	kept := a.days[day][:0:0]

	for _, logged := range a.days[day] {
		if named == "" || logged["type"] != kind || text(logged[idFields[kind]]) != named {
			kept = append(kept, logged)
		}
	}

	a.days[day] = kept
}

// asked is a day as a request writes it, 2026-3-7, however it is written;
// what is no day is as it was.
func asked(day string) string {
	var year, month, date int

	if _, err := fmt.Sscanf(day, "%d-%d-%d", &year, &month, &date); err != nil {
		return day
	}

	return fmt.Sprintf("%d-%d-%d", year, month, date)
}

// answered is a day as an answer writes it, 2026-03-07; what is no day is
// as it was.
func answered(day string) string {
	var year, month, date int

	if _, err := fmt.Sscanf(day, "%d-%d-%d", &year, &month, &date); err != nil {
		return day
	}

	return fmt.Sprintf("%04d-%02d-%02d", year, month, date)
}

// field is the field of a decoded body when it is a T, and T's zero value
// otherwise: the fake reads what it is sent as leniently as it can.
func field[T any](from map[string]any, key string) T {
	value, isT := from[key].(T)
	if !isT {
		var zero T

		return zero
	}

	return value
}

// float is a number of a decoded body, or of an entry a test logged, as a
// float64; zero for anything else.
func float(value any) float64 {
	switch number := value.(type) {
	case json.Number:
		n, _ := number.Float64()

		return n
	case float64:
		return number
	case int:
		return float64(number)
	}

	return 0
}

// integer is a number of a decoded body as an int64; zero for anything
// else.
func integer(value any) int64 {
	switch number := value.(type) {
	case json.Number:
		n, _ := number.Int64()

		return n
	case int64:
		return number
	case int:
		return int64(number)
	}

	return 0
}
