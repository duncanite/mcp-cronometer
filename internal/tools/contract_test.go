package tools_test

// The contract: the tools on a server, for one account.
//
//   - A tool that changes nothing says so, and one that may destroy what
//     the account holds says that.
//   - A tool given no date answers for today in the account's time zone,
//     and says which day that is.
//   - A diary group is named, by one of the names the account shows,
//     whatever its case; a name the account does not show, or shows twice,
//     is refused with the names there are.
//   - What a tool refuses is an error result, never a result that reads as
//     a success.
//   - A call is logged as its tool, how it ended, in one word of six, and
//     how long it took: nothing of what was asked or answered, nothing of
//     the account's.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
	"github.com/duncanite/mcp-cronometer/internal/tools"
)

const (
	march7     = "2026-03-07"
	march7Wire = "2026-3-7"
)

// served is a client's session with a server that has the tools, on the
// fake's account.
func served(t *testing.T) (*mcp.ClientSession, *cronometertest.API) {
	t.Helper()

	api := cronometertest.New()
	t.Cleanup(api.Close)

	account := cronometer.New(
		cronometer.Credentials{Email: cronometertest.Email, Password: cronometertest.Password},
		cronometer.Options{BaseURL: api.URL, HTTP: api.Client()},
	)

	server := mcp.NewServer(&mcp.Implementation{Name: "tools", Version: "test"}, nil)
	tools.Add(server, account)

	serverSide, clientSide := mcp.NewInMemoryTransports()

	if _, err := server.Connect(t.Context(), serverSide, nil); err != nil {
		t.Fatal(err)
	}

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).
		Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() })

	return session, api
}

// call is a tool's answer: what it returned, or the text of its refusal.
func call(t *testing.T, session *mcp.ClientSession, tool string, arguments map[string]any) (map[string]any, string) {
	t.Helper()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}

	if result.IsError {
		text, isText := result.Content[0].(*mcp.TextContent)
		if !isText {
			t.Fatalf("%s refused with %v, which is no text", tool, result.Content[0])
		}

		return nil, text.Text
	}

	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}

	var answered map[string]any
	if err = json.Unmarshal(raw, &answered); err != nil {
		t.Fatal(err)
	}

	return answered, ""
}

// item is the object at an index of a list an answer holds, or the test
// fails.
func item(t *testing.T, answered map[string]any, list string, index int) map[string]any {
	t.Helper()

	items, isList := answered[list].([]any)
	if !isList || index >= len(items) {
		t.Fatalf("%s is %v, want a list of more than %d", list, answered[list], index)
	}

	object, isObject := items[index].(map[string]any)
	if !isObject {
		t.Fatalf("%s[%d] is %v, want an object", list, index, items[index])
	}

	return object
}

// list is the list an answer holds under a key, or the test fails.
func list(t *testing.T, answered map[string]any, key string) []any {
	t.Helper()

	items, isList := answered[key].([]any)
	if !isList {
		t.Fatalf("%s is %v, want a list", key, answered[key])
	}

	return items
}

// written is a tool's answer as the JSON it is, its numbers as they are
// written.
func written(t *testing.T, session *mcp.ClientSession, tool string, arguments map[string]any) string {
	t.Helper()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil || result.IsError {
		t.Fatalf("%s: %v %v", tool, err, result)
	}

	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

// TestTools: the tools, and what each says of itself.
func TestTools(t *testing.T) {
	t.Parallel()

	session, _ := served(t)

	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}

	for _, tool := range listed.Tools {
		destroys := tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint
		got[tool.Name] = fmt.Sprintf("reads=%t destroys=%t", tool.Annotations.ReadOnlyHint, destroys)

		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
	}

	want := map[string]string{
		"diary": "reads=true destroys=false", "nutrition": "reads=true destroys=false",
		"search_foods": "reads=true destroys=false", "food": "reads=true destroys=false",
		"add_entry": "reads=false destroys=false", "update_entry": "reads=false destroys=true",
		"remove_entries": "reads=false destroys=true",
		"add_note":       "reads=false destroys=false", "update_note": "reads=false destroys=true",
		"set_day_complete": "reads=false destroys=false", "copy_day": "reads=false destroys=false",
		"search_activities": "reads=true destroys=false", "add_exercise": "reads=false destroys=false",
		"biometric_metrics": "reads=true destroys=false", "biometrics": "reads=true destroys=false",
		"add_biometric": "reads=false destroys=false",
		"recent_foods":  "reads=true destroys=false", "frequent_foods": "reads=true destroys=false",
		"add_custom_food": "reads=false destroys=false", "update_custom_food": "reads=false destroys=true",
		"delete_custom_food": "reads=false destroys=true",
		"add_recipe":         "reads=false destroys=false", "update_recipe": "reads=false destroys=true",
		"delete_recipe": "reads=false destroys=true",
		"import_recipe": "reads=false destroys=false",
		"targets":       "reads=true destroys=false", "set_macro_targets": "reads=false destroys=true",
		"set_macro_split": "reads=false destroys=true", "fasts": "reads=true destroys=false",
		"fasting_stats": "reads=true destroys=false",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("tools: %v, want %v", got, want)
	}
}

// TestLogAFood: a food is found, read, logged in a group named in another
// case, read back in the diary, changed, moved and removed.
func TestLogAFood(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	found, _ := call(t, session, "search_foods", map[string]any{"query": "oats"})
	hit := item(t, found, "foods", 0)

	if hit["foodId"] != float64(cronometertest.OatsID) || hit["name"] != "Rolled oats" {
		t.Fatalf("search: %v", found)
	}

	read, _ := call(t, session, "food", map[string]any{"foodId": hit["foodId"]})
	cup := item(t, read, "measures", 1)

	if read["per"] != "100 g" || cup["name"] != "cup" || cup["grams"] != float64(80) || cup["servings"] != false {
		t.Fatalf("food: %v", read)
	}

	stew, _ := call(t, session, "food", map[string]any{"foodId": cronometertest.StewID})
	if stew["per"] != "1 serving" {
		t.Fatalf("a food counted in servings: %v", stew)
	}

	logged, refusal := call(t, session, "add_entry", map[string]any{
		"foodId": hit["foodId"], "measureId": cup["measureId"], "amount": 40,
		"group": " lunch ", "date": march7, "time": "12:30",
	})
	if refusal != "" || logged["date"] != march7 || logged["group"] != "Lunch" {
		t.Fatalf("add_entry: %v %s", logged, refusal)
	}

	if entries := api.Entries(march7Wire); len(entries) != 1 || entries[0]["time"] != "12:30:0" ||
		entries[0]["order"] != json.Number("131073") {
		t.Fatalf("logged: %v", entries)
	}

	day, _ := call(t, session, "diary", map[string]any{"date": march7})
	line := item(t, day, "entries", 0)
	want := map[string]any{
		"entryId": logged["entryId"], "kind": "Serving", "name": "Rolled oats", "group": "Lunch",
		"foodId": float64(cronometertest.OatsID), "measureId": float64(cronometertest.OatsCupID), "measure": "cup",
		"amount": float64(40), "unit": "g", "kcal": float64(152), "proteinG": 5.2, "carbsG": 27.2, "fatG": 2.6,
	}

	if fmt.Sprint(line) != fmt.Sprint(want) {
		t.Fatalf("diary entry: %v, want %v", line, want)
	}

	if fmt.Sprint(day["groups"]) != "[map[name:Uncategorized] map[name:Breakfast] map[name:Lunch] "+
		"map[name:Dinner] map[name:Snacks]]" ||
		fmt.Sprint(day["energy"]) != "map[consumedKcal:152 remainingKcal:1848 targetKcal:2000]" {
		t.Fatalf("diary: %v", day)
	}

	consumed, _ := call(t, session, "nutrition", map[string]any{"date": march7})
	if first := item(t, consumed, "nutrients", 0); consumed["date"] != march7 ||
		fmt.Sprint(first) != "map[amount:152 category:General name:Energy unit:kcal]" {
		t.Fatalf("nutrition: %v", consumed)
	}

	_, refusal = call(t, session, "update_entry", map[string]any{
		"entryId": logged["entryId"], "date": march7, "amount": 60, "group": "DINNER",
	})
	if entries := api.Entries(march7Wire); refusal != "" || len(entries) != 1 ||
		entries[0]["grams"] != json.Number("60") || entries[0]["order"] != json.Number("196609") {
		t.Fatalf("update_entry: %s %v", refusal, entries)
	}

	removed, refusal := call(t, session, "remove_entries", map[string]any{
		"entryIds": []any{logged["entryId"]}, "date": march7,
	})
	if refusal != "" || len(api.Entries(march7Wire)) != 0 || removed["date"] != march7 {
		t.Fatalf("remove_entries: %v %s", removed, refusal)
	}
}

// TestEntryKinds: the diary lists an entry of any kind under an id that
// says its kind, since two kinds may give the same number, and
// remove_entries removes the one named and no other.
func TestEntryKinds(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	api.Log(march7Wire, map[string]any{
		"type": "Serving", "servingId": "77", "foodId": cronometertest.OatsID,
		"measureId": cronometertest.OatsGramID, "grams": 10, "order": 65537,
	})
	api.Log(march7Wire, map[string]any{"type": "Note", "noteId": "77", "text": "ate late", "order": 131073})
	api.Log(march7Wire, map[string]any{
		"type": "Exercise", "exerciseId": "77", "activityId": 1342, "minutes": 30,
		"calories": -123.456, "order": 196609,
	})
	api.Log(march7Wire, map[string]any{
		"type": "Biometric", "biometricId": "77", "metricId": 1, "unitId": 2,
		"amount": 0, "order": 1,
	})

	day, refusal := call(t, session, "diary", map[string]any{"date": march7})
	if refusal != "" {
		t.Fatal(refusal)
	}

	for index, want := range []string{
		"map[amount:10 carbsG:6.8 entryId:77 fatG:0.65 foodId:1001 group:Breakfast kcal:38 kind:Serving " +
			"measure:g measureId:11 name:Rolled oats proteinG:1.3 unit:g]",
		"map[entryId:note:77 group:Lunch kind:Note text:ate late]",
		"map[activityId:1342 burnedKcal:123.46 entryId:exercise:77 group:Dinner kind:Exercise minutes:30 " +
			"name:Treadmill Walking]",
		"map[entryId:biometric:77 group:Uncategorized kind:Biometric metricId:1 name:Weight unit:lbs unitId:2 value:0]",
	} {
		if got := fmt.Sprint(item(t, day, "entries", index)); got != want {
			t.Errorf("entry %d: %s, want %s", index, got, want)
		}
	}

	_, refusal = call(t, session, "remove_entries", map[string]any{
		"entryIds": []any{"note:77", "Biometric:77"}, "date": march7,
	})
	if left := api.Entries(march7Wire); refusal != "" || len(left) != 2 || left[0]["type"] != "Serving" ||
		left[1]["type"] != "Exercise" {
		t.Fatalf("remove_entries: %s, left %v", refusal, left)
	}

	_, refusal = call(t, session, "remove_entries", map[string]any{"entryIds": []any{"exercise:77"}, "date": march7})
	if left := api.Entries(march7Wire); refusal != "" || len(left) != 1 || left[0]["type"] != "Serving" {
		t.Fatalf("remove_entries: %s, left %v", refusal, left)
	}
}

// TestNotes: add_note writes a note in the group named and answers with
// the id diary lists it under, which update_note and remove_entries take.
func TestNotes(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	written, refusal := call(t, session, "add_note", map[string]any{
		"text": "ate late", "group": "dinner", "date": march7, "time": "21:40",
	})
	if refusal != "" || written["date"] != march7 || written["group"] != "Dinner" {
		t.Fatalf("add_note: %v %s", written, refusal)
	}

	logged := api.Entries(march7Wire)
	if len(logged) != 1 || logged[0]["text"] != "ate late" || logged[0]["time"] != "21:40:00" ||
		logged[0]["order"] != int64(196609) || written["entryId"] != fmt.Sprintf("note:%v", logged[0]["noteId"]) {
		t.Fatalf("the note: %v, answered %v", logged, written)
	}

	day, _ := call(t, session, "diary", map[string]any{"date": march7})
	if line := item(t, day, "entries", 0); line["entryId"] != written["entryId"] || line["text"] != "ate late" {
		t.Fatalf("diary: %v", line)
	}

	changed, refusal := call(t, session, "update_note", map[string]any{
		"entryId": written["entryId"], "text": "ate very late", "date": march7,
	})
	if logged = api.Entries(march7Wire); refusal != "" || changed["date"] != march7 || len(logged) != 1 ||
		logged[0]["text"] != "ate very late" || logged[0]["time"] != "21:40:00" {
		t.Fatalf("update_note: %v %s, the note %v", changed, refusal, logged)
	}

	_, refusal = call(t, session, "remove_entries", map[string]any{
		"entryIds": []any{written["entryId"]}, "date": march7,
	})
	if refusal != "" || len(api.Entries(march7Wire)) != 0 {
		t.Fatalf("remove_entries: %s, left %v", refusal, api.Entries(march7Wire))
	}
}

// TestDays: set_day_complete marks the day named; copy_day adds a day's
// entries to another, and copies the day before when told no other.
func TestDays(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	api.Log("2026-3-6", map[string]any{
		"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID,
		"grams": 10, "order": 65537,
	})
	api.Log("2026-3-1", map[string]any{"type": "Note", "text": "older"})
	api.Log(march7Wire, map[string]any{"type": "Note", "text": "kept"})

	marked, refusal := call(t, session, "set_day_complete", map[string]any{"date": march7, "complete": true})
	if refusal != "" || fmt.Sprint(marked) != "map[complete:true date:2026-03-07]" || !api.Completed[march7Wire] {
		t.Fatalf("set_day_complete: %v %s", marked, refusal)
	}

	marked, refusal = call(t, session, "set_day_complete", map[string]any{"date": march7, "complete": false})
	if refusal != "" || fmt.Sprint(marked) != "map[complete:false date:2026-03-07]" || api.Completed[march7Wire] {
		t.Fatalf("set_day_complete, to not complete: %v %s", marked, refusal)
	}

	made, refusal := call(t, session, "copy_day", map[string]any{"to": march7})
	if left := api.Entries(march7Wire); refusal != "" || fmt.Sprint(made) != "map[from:2026-03-06 to:2026-03-07]" ||
		len(left) != 2 || left[0]["text"] != "kept" || left[1]["grams"] != 10 {
		t.Fatalf("copy_day: %v %s, the day %v", made, refusal, api.Entries(march7Wire))
	}

	made, refusal = call(t, session, "copy_day", map[string]any{"from": "2026-03-01", "to": march7})
	if left := api.Entries(march7Wire); refusal != "" || fmt.Sprint(made) != "map[from:2026-03-01 to:2026-03-07]" ||
		len(left) != 3 || left[2]["text"] != "older" {
		t.Fatalf("copy_day, from a day named: %v %s, the day %v", made, refusal, api.Entries(march7Wire))
	}
}

// TestExercises: search_activities finds the activities that have every
// word asked, in either catalogue; add_exercise logs one in the group
// named, and diary lists it by its activity's name.
func TestExercises(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	api.Prefs = map[string]any{"weightInKG": 80.0}

	found, refusal := call(t, session, "search_activities", map[string]any{"query": " WALKING  moderate"})
	if refusal != "" || fmt.Sprint(found) !=
		"map[activities:[map[activityId:12 name:Walking 3.0 mph, moderate]] matched:1]" {
		t.Fatalf("search_activities: %v %s", found, refusal)
	}

	found, _ = call(t, session, "search_activities", map[string]any{"query": "walking"})
	if fmt.Sprint(found) != "map[activities:[map[activityId:1342 name:Treadmill Walking] "+
		"map[activityId:12 name:Walking 3.0 mph, moderate]] matched:2]" {
		t.Fatalf("search_activities, in both catalogues: %v", found)
	}

	if found, _ = call(t, session, "search_activities", map[string]any{"query": "rowing"}); fmt.Sprint(found) !=
		"map[activities:[] matched:0]" {
		t.Fatalf("search_activities, for nothing there is: %v", found)
	}

	done, refusal := call(t, session, "add_exercise", map[string]any{
		"activityId": cronometertest.TreadmillID, "minutes": 30, "burnedKcal": 123.4, "group": "snacks",
		"date": march7,
	})

	logged := api.Entries(march7Wire)
	if refusal != "" || len(logged) != 1 || done["group"] != "Snacks" || done["date"] != march7 ||
		done["entryId"] != fmt.Sprintf("exercise:%v", logged[0]["exerciseId"]) {
		t.Fatalf("add_exercise: %v %s, logged %v", done, refusal, logged)
	}

	day, _ := call(t, session, "diary", map[string]any{"date": march7})
	if got := fmt.Sprint(item(t, day, "entries", 0)); got != fmt.Sprintf("map[activityId:1342 burnedKcal:123.4 "+
		"entryId:%s group:Snacks kind:Exercise minutes:30 name:Treadmill Walking]", done["entryId"]) {
		t.Fatalf("diary: %s", got)
	}
}

// TestActivitiesListed: a search that matches more activities than a tool
// lists counts them all and lists the first fifty.
func TestActivitiesListed(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	for number := range 60 {
		api.Older = append(api.Older, cronometertest.Activity{ID: int64(100 + number), Name: "Rowing, any pace"})
	}

	found, refusal := call(t, session, "search_activities", map[string]any{"query": "rowing"})

	listed, isList := found["activities"].([]any)
	if refusal != "" || !isList || len(listed) != 50 || found["matched"] != float64(60) ||
		fmt.Sprint(listed[49]) != "map[activityId:149 name:Rowing, any pace]" {
		t.Fatalf("search_activities: %d listed, %v matched, %s", len(listed), found["matched"], refusal)
	}
}

// TestBiometrics: biometric_metrics lists what can be measured with its
// units; add_biometric records a reading, which diary lists by its metric
// and unit; biometrics reads a metric's days, thirty back when told no
// first day.
func TestBiometrics(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	known, refusal := call(t, session, "biometric_metrics", map[string]any{})
	if refusal != "" || fmt.Sprint(known) != "map[metrics:[map[metricId:1 name:Weight units:[map[name:kg unitId:1] "+
		"map[name:lbs unitId:2]]] map[metricId:8 name:Body Fat units:[map[name:% unitId:13]]]]]" {
		t.Fatalf("biometric_metrics: %v %s", known, refusal)
	}

	api.Log("2026-2-5", map[string]any{"type": "Biometric", "metricId": 1, "unitId": 1, "amount": 99})
	api.Log("2026-2-6", map[string]any{"type": "Biometric", "metricId": 1, "unitId": 1, "amount": 81})
	api.Log("2026-2-6", map[string]any{"type": "Biometric", "metricId": 1, "unitId": 1, "amount": 80})
	api.Log(march7Wire, map[string]any{"type": "Biometric", "metricId": 8, "unitId": 13, "amount": 20})

	taken, refusal := call(t, session, "add_biometric", map[string]any{
		"metricId": cronometertest.WeightID, "unitId": cronometertest.KilogramsID, "value": 79.456, "date": march7,
	})

	logged := api.Entries(march7Wire)
	if refusal != "" || len(logged) != 2 || taken["date"] != march7 ||
		taken["entryId"] != fmt.Sprintf("biometric:%v", logged[1]["biometricId"]) {
		t.Fatalf("add_biometric: %v %s, logged %v", taken, refusal, logged)
	}

	day, _ := call(t, session, "diary", map[string]any{"date": march7})
	if got := fmt.Sprint(item(t, day, "entries", 1)); got != fmt.Sprintf("map[entryId:%s group:Uncategorized "+
		"kind:Biometric metricId:1 name:Weight unit:kg unitId:1 value:79.46]", taken["entryId"]) {
		t.Fatalf("diary: %s", got)
	}

	// Thirty days before the seventh of March is the fifth of February.
	read, refusal := call(t, session, "biometrics", map[string]any{"metricId": 1, "unitId": 1, "to": march7})
	if refusal != "" || fmt.Sprint(read) != "map[from:2026-02-05 metricId:1 readings:[map[date:2026-02-05 value:99] "+
		"map[date:2026-02-06 value:80.5] map[date:2026-03-07 value:79.46]] to:2026-03-07 unitId:1]" {
		t.Fatalf("biometrics: %v %s", read, refusal)
	}

	read, _ = call(t, session, "biometrics", map[string]any{
		"metricId": 1, "unitId": 1, "from": "2026-02-06", "to": "2026-02-06",
	})
	if fmt.Sprint(read["readings"]) != "[map[date:2026-02-06 value:80.5]]" {
		t.Fatalf("biometrics, of one day: %v", read)
	}
}

// TestRememberedFoods: recent_foods lists the foods Cronometer remembers,
// the latest first; frequent_foods the most often logged first, those that
// rank the same the latest first; both narrow to the words asked.
func TestRememberedFoods(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	api.Foods[3003] = cronometertest.Food{
		ID: 3003, Name: "Steel-cut oats", Source: "Custom", DefaultMeasureID: 31,
		Measures: []cronometertest.Measure{{ID: 31, Name: "bowl", Type: "Weight", Amount: 1, Value: 250}},
	}
	// The oldest first, as the API gives them.
	api.Recent = []cronometertest.Remembered{
		{FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Grams: 80.004, Count: 5},
		{FoodID: cronometertest.StewID, MeasureID: cronometertest.StewServingID, Grams: 1.5, Count: 9},
		{FoodID: 3003, MeasureID: 31, Grams: 250, Count: 5},
	}

	const (
		steel = "map[amount:250 foodId:3003 measure:bowl measureId:31 name:Steel-cut oats rank:5 source:Custom unit:g]"
		stew  = "map[amount:1.5 foodId:2002 measure:serving measureId:21 name:Lentil stew rank:9 source:Custom " +
			"unit:servings]"
		rolled = "map[amount:80 foodId:1001 measure:cup measureId:12 name:Rolled oats rank:5 source:NCCDB unit:g]"
	)

	for _, asked := range []struct {
		tool  string
		query map[string]any
		want  []string
	}{
		{"recent_foods", map[string]any{}, []string{steel, stew, rolled}},
		{"frequent_foods", map[string]any{}, []string{stew, steel, rolled}},
		{"recent_foods", map[string]any{"query": "OATS"}, []string{steel, rolled}},
		{"frequent_foods", map[string]any{"query": "oats rolled"}, []string{rolled}},
		{"recent_foods", map[string]any{"query": "rice"}, []string{}},
	} {
		listed, refusal := call(t, session, asked.tool, asked.query)
		if refusal != "" || fmt.Sprint(listed["foods"]) != fmt.Sprint(asked.want) {
			t.Errorf("%s %v: %v %s, want %v", asked.tool, asked.query, listed["foods"], refusal, asked.want)
		}
	}
}

// TestFrequentFoodsTies: among many foods, those that rank the same are
// listed the latest first.
func TestFrequentFoodsTies(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	const foods = 60

	for number := range foods {
		id := int64(5000 + number)
		api.Foods[id] = cronometertest.Food{
			ID: id, Name: fmt.Sprintf("Food %02d", number), DefaultMeasureID: 1,
			Measures: []cronometertest.Measure{{ID: 1, Name: "g", Type: "Weight", Amount: 1, Value: 1}},
		}
		// Three ranks, in turn; the oldest first.
		api.Recent = append(api.Recent, cronometertest.Remembered{
			FoodID: id, MeasureID: 1, Grams: 1, Count: int64(number % 3),
		})
	}

	listed, refusal := call(t, session, "frequent_foods", map[string]any{})
	if refusal != "" {
		t.Fatal(refusal)
	}

	var want []string

	for rank := 2; rank >= 0; rank-- {
		for number := foods - 1; number >= 0; number-- {
			if number%3 == rank {
				want = append(want, fmt.Sprintf("Food %02d", number))
			}
		}
	}

	for index, name := range want {
		if got := item(t, listed, "foods", index)["name"]; got != name {
			t.Fatalf("food %d is %v, want %s", index, got, name)
		}
	}
}

// TestCustomFoods: add_custom_food makes a food from what a serving holds
// and answers with it as food does; update_custom_food changes it,
// delete_custom_food takes it out of the searches.
func TestCustomFoods(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	made, refusal := call(t, session, "add_custom_food", map[string]any{
		"name": "Oat bar", "servingName": "bar", "servingGrams": 40, "kcal": 150, "proteinG": 4, "fatG": 6,
		"carbsG": 20, "nutrients": []any{map[string]any{"name": " energy ", "amount": 0}},
	})
	if refusal == "" || made != nil {
		t.Fatalf("a nutrient given twice: %v %s", made, refusal)
	}

	made, refusal = call(t, session, "add_custom_food", map[string]any{
		"name": "Oat bar", "servingGrams": 40, "kcal": 150, "proteinG": 4, "fatG": 6, "carbsG": 20, "fiberG": 2,
		"barcodes": []any{"9638-5074"},
	})
	if refusal != "" || made["name"] != "Oat bar" || made["source"] != "Custom" || made["per"] != "100 g" ||
		fmt.Sprint(
			item(t, made, "measures", 0),
		) != "map[grams:40 measureId:900 name:serving quantity:1 servings:false]" {
		t.Fatalf("add_custom_food: %v %s", made, refusal)
	}

	// What 100 grams hold, from what one serving of 40 does.
	energy := ""

	for index := range list(t, made, "nutrients") {
		if one := item(t, made, "nutrients", index); one["name"] == "Energy" {
			energy = fmt.Sprint(one["amount"])
		}
	}

	if energy != "375" {
		t.Fatalf("100 g hold %s kcal: %v", energy, made["nutrients"])
	}

	changed, refusal := call(t, session, "update_custom_food", map[string]any{
		"foodId": made["foodId"], "name": "Oat bar, large", "servingName": "2 bars", "servingGrams": 80,
		"nutrients": []any{map[string]any{"name": "PROTEIN", "amount": 8}},
	})
	if refusal != "" || changed["name"] != "Oat bar, large" ||
		fmt.Sprint(
			item(t, changed, "measures", 0),
		) != "map[grams:80 measureId:900 name:bars quantity:2 servings:false]" {
		t.Fatalf("update_custom_food: %v %s", changed, refusal)
	}

	changed, refusal = call(
		t,
		session,
		"update_custom_food",
		map[string]any{"foodId": made["foodId"], "servingQuantity": 3},
	)
	if bars := fmt.Sprint(item(t, changed, "measures", 0)); refusal != "" ||
		bars != "map[grams:80 measureId:900 name:bars quantity:3 servings:false]" {
		t.Fatalf("update_custom_food, of how many a serving is: %s %s", bars, refusal)
	}

	// What the instructions say to do with a food made: log it.
	logged, refusal := call(t, session, "add_entry", map[string]any{
		"foodId": made["foodId"], "measureId": 900, "amount": 80, "group": "Snacks", "date": march7, "time": "16:00",
	})

	day, _ := call(t, session, "diary", map[string]any{"date": march7})
	if line := item(t, day, "entries", 0); refusal != "" || line["entryId"] != logged["entryId"] ||
		line["name"] != "Oat bar, large" || line["measure"] != "bars" || line["kcal"] != float64(300) {
		t.Fatalf("the food made, logged: %v %s", line, refusal)
	}

	found, _ := call(t, session, "search_foods", map[string]any{"query": "oat bar"})
	if hits := list(t, found, "foods"); len(hits) != 1 {
		t.Fatalf("the food is found %d times", len(hits))
	}

	retired, refusal := call(t, session, "delete_custom_food", map[string]any{"foodId": made["foodId"]})
	if refusal != "" || retired["foodId"] != made["foodId"] {
		t.Fatalf("delete_custom_food: %v %s", retired, refusal)
	}

	found, _ = call(t, session, "search_foods", map[string]any{"query": "oat bar"})
	if hits := list(t, found, "foods"); len(hits) != 0 || len(api.Custom) != 1 {
		t.Fatalf("a retired food is found %d times, of %d foods kept", len(hits), len(api.Custom))
	}
}

// failing has the API answer a 502 to a route from its nth request on.
func failing(api *cronometertest.API, route string, from int) {
	seen := 0

	api.Fail = func(path string) bool {
		if path == route {
			seen++
		}

		return path == route && seen >= from
	}
}

// TestMadeIsAnsweredAsMade: a food that was made, or changed, and that
// cannot then be read for the tool's answer, is answered as made, by its
// id and with a warning: a refusal would have it made again.
func TestMadeIsAnsweredAsMade(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	failing(api, "/api/v2/get_foods", 1)

	made, refusal := call(t, session, "add_custom_food", map[string]any{
		"name": "Bar", "servingGrams": 40, "kcal": 150, "proteinG": 4, "fatG": 6, "carbsG": 20,
	})
	if refusal != "" || made["foodId"] != float64(81460655) || made["name"] != "Bar" || len(api.Custom) != 1 ||
		!strings.Contains(fmt.Sprint(made["warning"]), "the food is made") ||
		!strings.Contains(fmt.Sprint(made["warning"]), "HTTP 502") {
		t.Fatalf("add_custom_food, the food made and not read: %v %s, %d foods", made, refusal, len(api.Custom))
	}

	changed, refusal := call(
		t,
		session,
		"update_custom_food",
		map[string]any{"foodId": made["foodId"], "name": "Bar 2"},
	)
	if refusal != "" || changed["foodId"] != made["foodId"] || api.Custom[81460655]["name"] != "Bar 2" ||
		!strings.Contains(fmt.Sprint(changed["warning"]), "the food is changed") {
		t.Fatalf("update_custom_food, the food changed and not read: %v %s", changed, refusal)
	}
}

// TestRecipes: add_recipe makes a recipe from foods and their weights and
// answers with it as food does, its ingredients among the rest;
// update_recipe changes it; delete_recipe retires it, or deletes it
// forever and says when it is still among the foods logged lately.
func TestRecipes(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	made, refusal := call(t, session, "add_recipe", map[string]any{
		"name": "Porridge", "servingGrams": 125,
		"ingredients": []any{
			map[string]any{"foodId": cronometertest.OatsID, "grams": 50},
			map[string]any{"foodId": cronometertest.OatsID, "grams": 200, "measureId": cronometertest.OatsCupID},
		},
	})
	if refusal != "" || made["name"] != "Porridge" || made["per"] != "100 g" ||
		fmt.Sprint(
			made["ingredients"],
		) != "[map[foodId:1001 grams:50 measureId:11] map[foodId:1001 grams:200 measureId:12]]" ||
		fmt.Sprint(
			item(t, made, "measures", 0),
		) != "map[grams:125 measureId:900 name:serving quantity:1 servings:false]" ||
		fmt.Sprint(
			item(t, made, "measures", 3),
		) != "map[grams:250 measureId:903 name:full recipe quantity:1 servings:false]" {
		t.Fatalf("add_recipe: %v %s", made, refusal)
	}

	changed, refusal := call(t, session, "update_recipe", map[string]any{
		"foodId": made["foodId"], "name": "Gruel", "servingGrams": 100,
		"ingredients": []any{map[string]any{"foodId": cronometertest.OatsID, "grams": 400}},
	})
	if refusal != "" || changed["name"] != "Gruel" || len(list(t, changed, "ingredients")) != 1 ||
		fmt.Sprint(
			item(t, changed, "measures", 0),
		) != "map[grams:100 measureId:900 name:serving quantity:1 servings:false]" ||
		fmt.Sprint(
			item(t, changed, "measures", 3),
		) != "map[grams:400 measureId:903 name:full recipe quantity:1 servings:false]" {
		t.Fatalf("update_recipe: %v %s", changed, refusal)
	}

	id, isNumber := made["foodId"].(float64)
	if !isNumber {
		t.Fatalf("the recipe's id is %v", made["foodId"])
	}

	api.Log(march7Wire, map[string]any{"foodId": int64(id), "measureId": 900, "grams": 100})
	api.Recent = []cronometertest.Remembered{{FoodID: int64(id), MeasureID: 900, Grams: 100}}

	gone, refusal := call(t, session, "delete_recipe", map[string]any{"foodId": made["foodId"]})
	if refusal != "" || fmt.Sprint(gone) != fmt.Sprintf("map[foodId:%v forever:false]", made["foodId"]) ||
		len(api.Custom) != 1 || len(api.Entries(march7Wire)) != 1 || len(api.Recent) != 1 {
		t.Fatalf(
			"delete_recipe, which forgets nothing: %v %s, %d foods kept, the diary %v",
			gone,
			refusal,
			len(api.Custom),
			api.Entries(march7Wire),
		)
	}

	api.ForgetRefused = true

	gone, refusal = call(t, session, "delete_recipe", map[string]any{"foodId": made["foodId"], "forever": true})
	if refusal != "" || gone["forever"] != true || !strings.Contains(fmt.Sprint(gone["warning"]), "is deleted") ||
		len(api.Custom) != 0 || len(api.Entries(march7Wire)) != 0 {
		t.Fatalf("delete_recipe, forever: %v %s, %d foods kept, the diary %v",
			gone, refusal, len(api.Custom), api.Entries(march7Wire))
	}
}

// TestRecipeForgotten: a recipe deleted forever is taken out of the foods
// logged lately, and the tool then has nothing to warn of.
func TestRecipeForgotten(t *testing.T) {
	t.Parallel()

	session, api := served(t)

	made, refusal := call(t, session, "add_recipe", map[string]any{
		"name": "Porridge", "ingredients": []any{map[string]any{"foodId": cronometertest.OatsID, "grams": 50}},
	})
	if refusal != "" {
		t.Fatal(refusal)
	}

	id, isNumber := made["foodId"].(float64)
	if !isNumber {
		t.Fatalf("the recipe's id is %v", made["foodId"])
	}

	api.Foods[int64(id)] = cronometertest.Food{ID: int64(id), Name: "Porridge"}
	api.Recent = []cronometertest.Remembered{
		{FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Grams: 80},
		{FoodID: int64(id), MeasureID: 900, Grams: 50},
	}

	gone, refusal := call(t, session, "delete_recipe", map[string]any{"foodId": id, "forever": true})
	if _, warned := gone["warning"]; refusal != "" || warned || len(api.Recent) != 1 ||
		api.Recent[0].FoodID != cronometertest.OatsID {
		t.Fatalf("delete_recipe, forever: %v %s, remembered %v", gone, refusal, api.Recent)
	}
}

// TestRecipeMadeIsAnsweredAsMade: a recipe reads its ingredients' foods
// before it is made; when the reading after fails, the recipe made, or
// changed, is answered as made.
func TestRecipeMadeIsAnsweredAsMade(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	failing(api, "/api/v2/get_foods", 2)

	oats := []any{map[string]any{"foodId": cronometertest.OatsID, "grams": 50}}

	made, refusal := call(t, session, "add_recipe", map[string]any{"name": "Porridge", "ingredients": oats})
	if refusal != "" || made["foodId"] != float64(81460655) || made["name"] != "Porridge" || len(api.Custom) != 1 ||
		!strings.Contains(fmt.Sprint(made["warning"]), "the recipe is made") {
		t.Fatalf("add_recipe, the recipe made and not read: %v %s, %d foods", made, refusal, len(api.Custom))
	}

	changed, refusal := call(t, session, "update_recipe", map[string]any{"foodId": made["foodId"], "name": "Gruel"})
	if refusal != "" || changed["foodId"] != made["foodId"] || api.Custom[81460655]["name"] != "Gruel" ||
		!strings.Contains(fmt.Sprint(changed["warning"]), "the recipe is changed") {
		t.Fatalf("update_recipe, the recipe changed and not read: %v %s", changed, refusal)
	}
}

// TestImportRecipe: import_recipe has the ingredients read, makes a recipe
// of the lines matched, under the name given or the one Cronometer
// proposes, and lists the lines left out; told to read only, it makes
// none.
func TestImportRecipe(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	api.Import = cronometertest.Import{Read: map[string]any{
		"recipe": map[string]any{"name": "Oat thing"},
		"entries": []any{
			map[string]any{
				"rawIngredientImport": "a cup of oats", "description": "oats", "servingSizeMatchFound": true,
				"topKFoodIds": []any{cronometertest.OatsID, 77},
				"ingredient":  map[string]any{"foodId": cronometertest.OatsID, "measureId": 12, "grams": 80.004},
			},
			map[string]any{"rawIngredientImport": "a pinch of love", "description": "love"},
		},
	}}

	read, refusal := call(t, session, "import_recipe", map[string]any{"ingredients": "a cup of oats", "readOnly": true})
	if _, made := read["recipe"]; refusal != "" || made || len(api.Custom) != 0 || read["name"] != "Oat thing" ||
		fmt.Sprint(read["matched"]) != "[map[foodId:1001 grams:80 line:a cup of oats measureId:12 others:[1001 77] "+
			"read:oats sized:true]]" ||
		fmt.Sprint(read["unmatched"]) != "[map[line:a pinch of love read:love sized:false]]" {
		t.Fatalf("import_recipe, to read only: %v %s", read, refusal)
	}

	made, refusal := call(t, session, "import_recipe", map[string]any{"ingredients": "a cup of oats"})

	recipe, isObject := made["recipe"].(map[string]any)
	if refusal != "" || !isObject || recipe["name"] != "Oat thing" || len(api.Custom) != 1 ||
		fmt.Sprint(recipe["ingredients"]) != "[map[foodId:1001 grams:80.004 measureId:12]]" {
		t.Fatalf("import_recipe: %v %s", made, refusal)
	}

	made, refusal = call(t, session, "import_recipe", map[string]any{"ingredients": "a cup of oats", "name": "Mine"})
	if recipe, isObject = made["recipe"].(map[string]any); refusal != "" || !isObject || recipe["name"] != "Mine" ||
		made["name"] != "Mine" {
		t.Fatalf("import_recipe, under a name: %v %s", made, refusal)
	}

	// Nothing matched makes no recipe, and says so.
	api.Import.Read = map[string]any{"entries": []any{map[string]any{"rawIngredientImport": "love"}}}

	made, refusal = call(t, session, "import_recipe", map[string]any{"ingredients": "love"})
	if made != nil || !strings.Contains(refusal, "a recipe of no ingredient") || len(api.Custom) != 2 {
		t.Fatalf("import_recipe, of nothing matched: %v %s", made, refusal)
	}
}

// TestImportMadeIsAnsweredAsMade: the recipe an import made is answered
// as made when it cannot then be read, with the lines it was made of.
func TestImportMadeIsAnsweredAsMade(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	api.Import = cronometertest.Import{Read: map[string]any{
		"recipe": map[string]any{"name": "Oat thing"},
		"entries": []any{map[string]any{
			"rawIngredientImport": "a cup of oats",
			"ingredient":          map[string]any{"foodId": cronometertest.OatsID, "measureId": 12, "grams": 80},
		}},
	}}
	failing(api, "/api/v2/get_foods", 2)

	made, refusal := call(t, session, "import_recipe", map[string]any{"ingredients": "a cup of oats"})

	recipe, isObject := made["recipe"].(map[string]any)
	if refusal != "" || !isObject || recipe["foodId"] != float64(81460655) || recipe["name"] != "Oat thing" ||
		!strings.Contains(fmt.Sprint(recipe["warning"]), "the recipe is made") || len(api.Custom) != 1 ||
		len(list(t, made, "matched")) != 1 {
		t.Fatalf("import_recipe, the recipe made and not read: %v %s, %d foods", made, refusal, len(api.Custom))
	}
}

// TestTargetTools: targets gives the way the account sets its targets, the
// grams, the shares, the weight goal and every nutrient's target by its
// name, with what Cronometer says of schedules and templates;
// set_macro_targets and set_macro_split change them and answer the same.
func TestTargetTools(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	api.Prefs = map[string]any{
		"macroIndex": "0", "weightGoal": "-1.0", "weightUnit": "Pounds", "targets.fixed.protein": "151.0",
		"targets.fixed.fats": "143.0", "targets.fixed.net.carbs": "30.0",
		"macroProtein": "1", "macroCarbs": "1", "macroLipids": "2",
	}
	api.Targets = []cronometertest.Target{
		{ID: cronometertest.Protein, Min: new(151.0), Max: new(151.0), Visible: true, Custom: true},
		{ID: 307, Min: new(1500.0), Max: new(2300.0), Visible: true},
	}

	read, refusal := call(t, session, "targets", map[string]any{})

	_, warned := read["warning"]
	if refusal != "" || warned || fmt.Sprintf(
		"%v %v %v %v %v %v",
		read["fixed"],
		read["mode"],
		read["nutrients"],
		read["shares"],
		read["weightGoalPerWeek"],
		read["weightUnit"],
	) != "map[fatG:143 netCarbsG:30 proteinG:151] fixed "+
		"[map[custom:true max:151 min:151 name:Protein unit:g] map[custom:false max:2300 min:1500 "+
		"name:nutrient 307]] map[carbsPct:25 fatPct:50 proteinPct:25] -1 Pounds" {
		t.Fatalf("targets: %v %s", read, refusal)
	}

	// What Cronometer says of schedules and templates is given on as it
	// came, a number past a float's sixteen digits among the rest.
	if given := written(t, session, "targets", map[string]any{}); !strings.Contains(given,
		`"schedules":{"result":"SUCCESS","schedules":[{"dayOfWeek":1,"templateId":7}]}`) ||
		!strings.Contains(given, `"templates":[{"id":9007199254740993,"name":"Rest day"}]`) {
		t.Fatalf("targets, as written: %s", given)
	}

	set, refusal := call(t, session, "set_macro_targets", map[string]any{
		"proteinG": 160, "weightGoalPerWeek": -1.5, "sodiumMgMax": 2000,
	})

	// A tool that set targets answers from where it set them, and no more.
	if _, has := set["schedules"]; has {
		t.Fatalf("set_macro_targets read the schedules: %v", set)
	}

	if refusal != "" || fmt.Sprint(set["fixed"]) != "map[fatG:143 netCarbsG:30 proteinG:160]" ||
		set["weightGoalPerWeek"] != -1.5 || api.Prefs["targets.fixed.protein.max"] != "160.0" ||
		fmt.Sprint(item(t, set, "nutrients", 1)) != "map[custom:true max:2000 min:1500 name:nutrient 307]" {
		t.Fatalf("set_macro_targets: %v %s", set, refusal)
	}

	if _, refusal = call(t, session, "set_macro_split", map[string]any{
		"proteinPct": 30, "carbsPct": 40, "fatPct": 30,
	}); !strings.Contains(refusal, "sets its targets as ratios") {
		t.Fatalf("set_macro_split, for an account in grams: %s", refusal)
	}

	api.Prefs["macroIndex"] = "6"

	set, refusal = call(t, session, "set_macro_split", map[string]any{"proteinPct": 30, "carbsPct": 40, "fatPct": 30})
	if refusal != "" || set["mode"] != "ratios" ||
		fmt.Sprint(set["shares"]) != "map[carbsPct:40 fatPct:30 proteinPct:30]" ||
		api.Prefs["macroLipids"] != "30.0" {
		t.Fatalf("set_macro_split: %v %s", set, refusal)
	}

	if _, refusal = call(t, session, "set_macro_targets", map[string]any{"fatG": 100}); !strings.Contains(
		refusal, "sets its targets in grams",
	) {
		t.Fatalf("set_macro_targets, for an account in ratios: %s", refusal)
	}

	api.Prefs["macroIndex"] = "3"

	if read, _ = call(t, session, "targets", map[string]any{}); read["mode"] != "other" {
		t.Fatalf("targets, of another mode: %v", read["mode"])
	}
}

// TestTargetsSetAreAnsweredAsSet: targets that were set, and that cannot
// then be read for the tool's answer, are answered as set, with a warning;
// targets whose schedules or templates cannot be read are answered without
// them, and say so.
func TestTargetsSetAreAnsweredAsSet(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	api.Prefs = map[string]any{"macroIndex": "6", "macroProtein": "1", "macroCarbs": "1", "macroLipids": "1"}

	// A third each, to the hundredth.
	read, _ := call(t, session, "targets", map[string]any{})
	if fmt.Sprint(read["shares"]) != "map[carbsPct:33.33 fatPct:33.33 proteinPct:33.33]" {
		t.Fatalf("shares: %v", read["shares"])
	}

	// From here the account is read once before the shares are set, once
	// to read them back, and no more.
	failing(api, "/api/v2/get_profile", 3)

	set, refusal := call(t, session, "set_macro_split", map[string]any{"proteinPct": 30, "carbsPct": 40, "fatPct": 30})
	if refusal != "" || api.Prefs["macroCarbs"] != "40.0" ||
		!strings.Contains(fmt.Sprint(set["warning"]), "the shares are set") {
		t.Fatalf("set_macro_split, the shares set and not read: %v %s, the account has %v", set, refusal, api.Prefs)
	}

	session, api = served(t)
	api.Prefs = map[string]any{"macroIndex": "0"}
	failing(api, "/api/v2/get_targets", 3)

	set, refusal = call(t, session, "set_macro_targets", map[string]any{"sodiumMgMax": 2000})
	if refusal != "" || len(api.Targets) != 1 || !strings.Contains(fmt.Sprint(set["warning"]), "the targets are set") {
		t.Fatalf(
			"set_macro_targets, the targets set and not read: %v %s, the account has %v",
			set,
			refusal,
			api.Targets,
		)
	}

	session, api = served(t)
	api.Prefs = map[string]any{"macroIndex": "0", "targets.fixed.protein": "151.0"}
	failing(api, "/api/v2/get_macro_schedules", 1)

	read, refusal = call(t, session, "targets", map[string]any{})

	_, scheduled := read["schedules"]
	if refusal != "" || scheduled || read["templates"] == nil || fmt.Sprint(read["fixed"]) != "map[proteinG:151]" ||
		!strings.Contains(fmt.Sprint(read["warning"]), "the schedules of the targets could not be read") {
		t.Fatalf("targets, the schedules not to be read: %v %s", read, refusal)
	}
}

// TestFasting: fasts gives the fasts of the days asked, thirty back when
// told no first day, and fasting_stats their summary, both as Cronometer
// gives them.
func TestFasting(t *testing.T) {
	t.Parallel()

	session, _ := served(t)

	read, refusal := call(t, session, "fasts", map[string]any{"to": march7})
	if refusal != "" || fmt.Sprint(read) != "map[fasts:map[fasts:[map[end:2026-3-7 hours:16.5 start:2026-2-5 "+
		"status:COMPLETED]] result:SUCCESS] from:2026-02-05 to:2026-03-07]" {
		t.Fatalf("fasts: %v %s", read, refusal)
	}

	read, refusal = call(t, session, "fasts", map[string]any{"from": "2026-03-01", "to": march7})
	if refusal != "" || read["from"] != "2026-03-01" {
		t.Fatalf("fasts, from a day: %v %s", read, refusal)
	}

	stats, refusal := call(t, session, "fasting_stats", map[string]any{})
	if refusal != "" || fmt.Sprint(stats) != "map[stats:map[completedFasts:12 longestFastHours:18.25 result:SUCCESS]]" {
		t.Fatalf("fasting_stats: %v %s", stats, refusal)
	}
}

// TestToday: a tool given no date answers for today in the account's time
// zone, which is not the machine's, and logs at the time it is there.
func TestToday(t *testing.T) {
	t.Parallel()

	session, _ := served(t)

	zone, err := time.LoadLocation(cronometertest.Zone)
	if err != nil {
		t.Fatal(err)
	}

	before := time.Now().In(zone).Format(time.DateOnly)
	day, _ := call(t, session, "diary", nil)
	logged, refusal := call(t, session, "add_entry", map[string]any{
		"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID, "amount": 10, "group": "Snacks",
	})
	after := time.Now().In(zone).Format(time.DateOnly)

	for _, answered := range []map[string]any{day, logged} {
		if date := fmt.Sprint(answered["date"]); refusal != "" || !slices.Contains([]string{before, after}, date) {
			t.Fatalf("today is %v, between %s and %s (%s)", answered["date"], before, after, refusal)
		}
	}

	session, api := served(t)
	api.Zone = ""

	if _, refusal = call(t, session, "diary", nil); !strings.Contains(refusal, "no time zone") {
		t.Fatalf("today, for an account with no time zone: %q", refusal)
	}

	_, refusal = call(t, session, "add_entry", map[string]any{
		"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID, "amount": 10, "group": "Snacks",
		"date": march7, "time": "07:00",
	})
	if refusal != "" || len(api.Entries(march7Wire)) != 1 {
		t.Fatalf("a day and a time given, for an account with no time zone: %q", refusal)
	}
}

// recorded is the log records a handler was given, at every level.
type recorded struct {
	mu      sync.Mutex
	records []map[string]string
}

func (*recorded) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorded) Handle(_ context.Context, record slog.Record) error {
	seen := map[string]string{"": record.Message}

	record.Attrs(func(attr slog.Attr) bool {
		seen[attr.Key] = attr.Value.String()

		return true
	})

	r.mu.Lock()
	defer r.mu.Unlock()

	r.records = append(r.records, seen)

	return nil
}

func (r *recorded) WithAttrs([]slog.Attr) slog.Handler { return r }

func (r *recorded) WithGroup(string) slog.Handler { return r }

// TestLogs: every tool called, rightly and wrongly, on an account whose
// groups, foods and days have names; each call is one record of the tool,
// one of seven words and a duration, and no record has a word of the
// account's.
//
//nolint:paralleltest // the log is the process's: no other test runs while it is replaced
func TestLogs(t *testing.T) {
	log := &recorded{}
	before := slog.Default()

	slog.SetDefault(slog.New(log))
	t.Cleanup(func() { slog.SetDefault(before) })

	session, api := served(t)
	api.Prefs = map[string]any{
		"DG02": "Elevenses", "weightInKG": 83.5, "macroIndex": "6", "weightUnit": "Pounds",
		"macroProtein": "20.0", "macroCarbs": "50.0", "macroLipids": "30.0",
	}
	api.Recent = []cronometertest.Remembered{
		{FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Grams: 80, Count: 5},
	}
	api.Import = cronometertest.Import{Read: map[string]any{
		"recipe": map[string]any{"name": "Broth"},
		"entries": []any{map[string]any{
			"rawIngredientImport": "a ladle of broth", "description": "broth",
			"ingredient": map[string]any{"foodId": cronometertest.OatsID, "measureId": 11, "grams": 120},
		}},
	}}
	logged := api.Log(march7Wire, map[string]any{
		"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID, "grams": 40, "order": 1<<16 | 1,
	})

	noted := api.Log(march7Wire, map[string]any{"type": "Note", "text": "felt faint", "order": 1<<16 | 2})

	calls := []struct {
		tool      string
		arguments map[string]any
		outcome   string
	}{
		{"diary", map[string]any{"date": march7}, "ok"},
		{"diary", map[string]any{"date": "2026-02-30"}, "argument"},
		{"nutrition", map[string]any{"date": march7}, "ok"},
		{"search_foods", map[string]any{"query": "oats"}, "ok"},
		{"search_foods", map[string]any{"query": " "}, "argument"},
		{"food", map[string]any{"foodId": cronometertest.OatsID}, "ok"},
		{"food", map[string]any{"foodId": 9}, "argument"},
		{"add_entry", map[string]any{
			"foodId": cronometertest.StewID, "measureId": cronometertest.StewServingID, "amount": 1,
			"group": "Elevenses", "date": march7, "time": "11:00",
		}, "ok"},
		{"add_entry", map[string]any{
			"foodId": 9, "measureId": 1, "amount": 1, "group": "Elevenses", "date": march7, "time": "11:00",
		}, "refused"},
		{
			"add_entry",
			map[string]any{
				"foodId":    cronometertest.OatsID,
				"measureId": 1,
				"amount":    1,
				"group":     "Supper",
				"date":      march7,
				"time":      "11:00",
			},
			"argument",
		},
		{"update_entry", map[string]any{"entryId": logged, "date": march7, "amount": 55, "group": "Dinner"}, "ok"},
		{"update_entry", map[string]any{"entryId": "12", "date": march7, "amount": 55}, "argument"},
		{"remove_entries", map[string]any{"entryIds": []any{logged}, "date": march7}, "ok"},
		{"remove_entries", map[string]any{"entryIds": []any{"12"}, "date": march7}, "argument"},
		{"add_note", map[string]any{
			"text": "felt queasy", "group": "Elevenses", "date": march7, "time": "11:00",
		}, "ok"},
		{"add_note", map[string]any{"text": "felt queasy", "group": "Supper", "date": march7}, "argument"},
		{"update_note", map[string]any{"entryId": "note:" + noted, "text": "felt bilious", "date": march7}, "ok"},
		{"update_note", map[string]any{"entryId": "note:12", "text": "felt bilious", "date": march7}, "argument"},
		{"set_day_complete", map[string]any{"date": march7, "complete": true}, "ok"},
		{"set_day_complete", map[string]any{"date": "2026-02-30", "complete": true}, "argument"},
		{"copy_day", map[string]any{"from": "2026-03-06", "to": march7}, "ok"},
		{"copy_day", map[string]any{"from": march7, "to": march7}, "argument"},
		{"search_activities", map[string]any{"query": "treadmill"}, "ok"},
		{"search_activities", map[string]any{"query": " "}, "argument"},
		{"add_exercise", map[string]any{
			"activityId": cronometertest.TreadmillID, "minutes": 37, "burnedKcal": 211, "group": "Elevenses",
			"date": march7,
		}, "ok"},
		{"add_exercise", map[string]any{
			"activityId": 9, "minutes": 37, "burnedKcal": 211, "group": "Elevenses", "date": march7,
		}, "refused"},
		{"biometric_metrics", map[string]any{}, "ok"},
		{"add_biometric", map[string]any{
			"metricId": cronometertest.WeightID, "unitId": cronometertest.KilogramsID, "value": 79.456, "date": march7,
		}, "ok"},
		{"add_biometric", map[string]any{"metricId": 2, "unitId": 1, "value": 79.456, "date": march7}, "refused"},
		{"biometrics", map[string]any{"metricId": cronometertest.WeightID, "unitId": 1, "to": march7}, "ok"},
		{"biometrics", map[string]any{
			"metricId": cronometertest.WeightID, "unitId": 1, "from": march7, "to": "2026-03-06",
		}, "argument"},
		{"recent_foods", map[string]any{"query": "rolled"}, "ok"},
		{"frequent_foods", map[string]any{}, "ok"},
		{"add_custom_food", map[string]any{
			"name": "Granola", "servingName": "handful", "servingGrams": 45, "kcal": 190, "proteinG": 4.5,
			"fatG": 7, "carbsG": 29, "barcodes": []any{"9638-5074"},
		}, "ok"},
		{"add_custom_food", map[string]any{
			"name": "Granola", "servingGrams": 45, "kcal": 190, "proteinG": 4.5, "fatG": 7, "carbsG": 29,
			"barcodes": []any{"4006381333932"},
		}, "argument"},
		// The first food the fake makes.
		{"update_custom_food", map[string]any{"foodId": 81460655, "name": "Muesli", "sodiumMg": 12.5}, "ok"},
		{"update_custom_food", map[string]any{"foodId": cronometertest.OatsID, "name": "Muesli"}, "argument"},
		{"delete_custom_food", map[string]any{"foodId": 81460655}, "ok"},
		{"delete_custom_food", map[string]any{"foodId": 9}, "refused"},
		// The second food the fake makes.
		{"add_recipe", map[string]any{
			"name": "Flapjack", "notes": "grandmother's", "servingName": "square", "servingGrams": 60,
			"ingredients": []any{map[string]any{"foodId": cronometertest.OatsID, "grams": 333}},
		}, "ok"},
		{"add_recipe", map[string]any{
			"name": "Flapjack", "ingredients": []any{map[string]any{"foodId": cronometertest.StewID, "grams": 333}},
		}, "argument"},
		{"update_recipe", map[string]any{"foodId": 81460656, "name": "Parkin", "servingGrams": 70}, "ok"},
		{"update_recipe", map[string]any{"foodId": cronometertest.OatsID, "name": "Parkin"}, "argument"},
		{"delete_recipe", map[string]any{"foodId": 81460656}, "ok"},
		{"delete_recipe", map[string]any{"foodId": 81460656, "forever": true}, "ok"},
		{"delete_recipe", map[string]any{"foodId": 81460656}, "refused"},
		{"import_recipe", map[string]any{"ingredients": "a ladle of broth", "name": "Consomme"}, "ok"},
		{"import_recipe", map[string]any{"ingredients": " "}, "argument"},
		{"targets", map[string]any{}, "ok"},
		{"set_macro_targets", map[string]any{"weightGoalPerWeek": -0.7, "sodiumMgMax": 1830}, "ok"},
		{"set_macro_targets", map[string]any{"proteinG": 163}, "refused"},
		{"set_macro_targets", map[string]any{"proteinG": 1630}, "argument"},
		{"set_macro_split", map[string]any{"proteinPct": 28, "carbsPct": 44, "fatPct": 28}, "ok"},
		{"set_macro_split", map[string]any{"proteinPct": 28, "carbsPct": 44, "fatPct": 29}, "argument"},
		{"fasts", map[string]any{"from": "2026-03-06", "to": march7}, "ok"},
		{"fasts", map[string]any{"from": march7, "to": "2026-03-06"}, "argument"},
		{"fasting_stats", map[string]any{}, "ok"},
	}

	called := map[string]bool{}

	for _, made := range calls {
		call(t, session, made.tool, made.arguments)

		called[made.tool] = true
	}

	// A tool this test does not call is one whose log nothing holds.
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, tool := range listed.Tools {
		if !called[tool.Name] {
			t.Errorf("%s is never called here", tool.Name)
		}
	}

	type made = struct {
		tool      string
		arguments map[string]any
		outcome   string
	}

	// A change the API has no answer for, and then nothing to connect to.
	api.Fail = func(path string) bool { return path == "/api/v2/set_complete" }

	calls = append(calls, made{"set_day_complete", map[string]any{"date": march7, "complete": true}, "unconfirmed"})

	call(t, session, "set_day_complete", map[string]any{"date": march7, "complete": true})

	api.Close()

	calls = append(calls, made{"search_foods", map[string]any{"query": "oats"}, "failed"})

	call(t, session, "search_foods", map[string]any{"query": "oats"})

	log.mu.Lock()
	defer log.mu.Unlock()

	if len(log.records) != len(calls) {
		t.Fatalf("%d records for %d calls: %v", len(log.records), len(calls), log.records)
	}

	for i, record := range log.records {
		if _, err := time.ParseDuration(record["duration"]); err != nil || len(record) != 4 ||
			record[""] != "tool called" || record["tool"] != calls[i].tool || record["outcome"] != calls[i].outcome {
			t.Errorf("call %d, %s: logged as %v, want the outcome %q", i, calls[i].tool, record, calls[i].outcome)
		}

		// A duration is digits, among which any number may be read.
		delete(record, "duration")

		for _, word := range []string{
			"Elevenses", "Supper", "Dinner", "oats", "Rolled", "stew", "Lentil", march7, "2026-02-30",
			logged, cronometertest.Email, cronometertest.Password, "session-", "1001", "11:00",
			noted, "queasy", "bilious", "faint", "2026-03-06", "treadmill", "1342", "211", "37", "83.5",
			"79.4", "weight", "kg",
			"granola", "muesli", "handful", "96385074", "9638", "4006381333932", "81460655", "190", "12.5",
			"flapjack", "parkin", "grandmother", "square", "333", "81460656",
			"ladle", "broth", "consomme",
			"-0.7", "1830", "163", "28", "44", "pounds", "18.25", "rest day",
		} {
			if text := strings.ToLower(fmt.Sprint(record)); strings.Contains(text, strings.ToLower(word)) {
				t.Errorf("call %d, %s: the record %v has %q", i, calls[i].tool, record, word)
			}
		}
	}
}

// TestRefusals: what a tool refuses is an error result that says why.
func TestRefusals(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	api.Prefs = map[string]any{"DG02": "Lunch", "DG05ON": "false"}

	entry := func(group string) map[string]any {
		return map[string]any{
			"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID, "amount": 10,
			"group": group, "date": march7, "time": "07:00",
		}
	}

	for name, attempt := range map[string]struct {
		tool      string
		arguments map[string]any
		says      string
	}{
		//nolint:dupword // the account shows two groups of that name
		"a group that is none":      {"add_entry", entry("Elevenses"), "Uncategorized, Lunch, Lunch, Dinner"},
		"a group the account hides": {"add_entry", entry("Snacks"), `no diary group "Snacks"`},
		"a name two groups have":    {"add_entry", entry("Lunch"), "2 diary groups named"},
		"a day that is none":        {"diary", map[string]any{"date": "2026-02-30"}, "YYYY-MM-DD"},
		"a time that is none":       {"add_entry", map[string]any{"foodId": 1, "measureId": 1, "amount": 1, "group": "Dinner", "date": march7, "time": "7pm"}, "HH:MM"},
		"an amount of nothing":      {"add_entry", map[string]any{"foodId": cronometertest.OatsID, "measureId": 11, "amount": 0, "group": "Dinner", "date": march7, "time": "07:00"}, "an amount of 0"},
		"an amount that is text":    {"add_entry", map[string]any{"foodId": 1, "measureId": 1, "amount": "a lot", "group": "Dinner"}, "amount"},
		"an entry that is none":     {"remove_entries", map[string]any{"entryIds": []any{"12"}, "date": march7}, `no serving "12"`},
		"a note that is none":       {"remove_entries", map[string]any{"entryIds": []any{"note:12"}, "date": march7}, `no note "12"`},
		"an entry of no kind":       {"remove_entries", map[string]any{"entryIds": []any{"photo:12"}, "date": march7}, "is no entry id"},
		"a note in no group":        {"add_note", map[string]any{"text": "x", "group": "Elevenses", "date": march7, "time": "07:00"}, `no diary group "Elevenses"`},
		"a note with no text":       {"add_note", map[string]any{"text": " ", "group": "Dinner", "date": march7, "time": "07:00"}, "a note with no text"},
		"a food to update_note":     {"update_note", map[string]any{"entryId": "12", "text": "x", "date": march7}, "is no note"},
		"a note that is not there":  {"update_note", map[string]any{"entryId": "note:12", "text": "x", "date": march7}, `no note "12"`},
		"a day copied onto itself":  {"copy_day", map[string]any{"from": march7, "to": march7}, "copied onto itself"},
		"a copy from no day":        {"copy_day", map[string]any{"from": "yesterday", "to": march7}, "YYYY-MM-DD"},
		"a day marked as nothing":   {"set_day_complete", map[string]any{"date": march7}, "complete"},
		"an exercise by no weight":  {"add_exercise", map[string]any{"activityId": cronometertest.TreadmillID, "minutes": 30, "burnedKcal": 100, "group": "Dinner", "date": march7}, "has no weight"},
		"an exercise of no time":    {"add_exercise", map[string]any{"activityId": cronometertest.TreadmillID, "minutes": 0, "burnedKcal": 100, "group": "Dinner", "date": march7}, "0 minutes"},
		"activities for no word":    {"search_activities", map[string]any{"query": "  "}, "empty query"},
		"a reading below nothing":   {"add_biometric", map[string]any{"metricId": 1, "unitId": 1, "value": -1, "date": march7}, "a reading of -1"},
		"a reading of no metric":    {"add_biometric", map[string]any{"metricId": 2, "unitId": 1, "value": 1, "date": march7}, "No such metric"},
		"readings back to front":    {"biometrics", map[string]any{"metricId": 1, "unitId": 1, "from": march7, "to": "2026-03-06"}, "is before"},
		"a food of no weight":       {"add_custom_food", map[string]any{"name": "x", "servingGrams": 0, "kcal": 1, "proteinG": 1, "fatG": 1, "carbsG": 1}, "a serving of 0 grams"},
		"a nutrient of no name":     {"add_custom_food", map[string]any{"name": "x", "servingGrams": 1, "kcal": 1, "proteinG": 1, "fatG": 1, "carbsG": 1, "nutrients": []any{map[string]any{"name": "Vibranium", "amount": 1}}}, `no nutrient named "Vibranium"`},
		"a barcode misread":         {"add_custom_food", map[string]any{"name": "x", "servingGrams": 1, "kcal": 1, "proteinG": 1, "fatG": 1, "carbsG": 1, "barcodes": []any{"4006381333932"}}, "wrong last digit"},
		"a food not the account's":  {"update_custom_food", map[string]any{"foodId": cronometertest.OatsID, "name": "x"}, "not one the account made"},
		"a food changed in nothing": {"update_custom_food", map[string]any{"foodId": cronometertest.OatsID}, "nothing to change"},
		"a food retired, not ours":  {"delete_custom_food", map[string]any{"foodId": cronometertest.OatsID}, "not one the account made"},
		"a recipe of nothing":       {"add_recipe", map[string]any{"name": "x", "ingredients": []any{}}, "a recipe of no ingredient"},
		"a recipe of servings":      {"add_recipe", map[string]any{"name": "x", "ingredients": []any{map[string]any{"foodId": cronometertest.StewID, "grams": 100}}}, "is counted in servings"},
		"a recipe that is a food":   {"update_recipe", map[string]any{"foodId": cronometertest.OatsID, "name": "x"}, "is no recipe the account made"},
		"a recipe that is none":     {"delete_recipe", map[string]any{"foodId": cronometertest.OatsID, "forever": true}, "is no recipe the account made"},
		"targets set to nothing":    {"set_macro_targets", map[string]any{}, "no target to set"},
		"shares that do not add up": {"set_macro_split", map[string]any{"proteinPct": 30, "carbsPct": 40, "fatPct": 31}, "add up to 101"},
		"fasts back to front":       {"fasts", map[string]any{"from": march7, "to": "2026-03-06"}, "is before"},
		"a note to update_entry":    {"update_entry", map[string]any{"entryId": "note:12", "amount": 2, "date": march7}, "is no food entry"},
		"a food that is none":       {"food", map[string]any{"foodId": 9}, "no food 9"},
		"an empty query":            {"search_foods", map[string]any{"query": ""}, "empty query"},
		"an unknown argument":       {"diary", map[string]any{"day": march7}, "day"},
	} {
		answered, refusal := call(t, session, attempt.tool, attempt.arguments)
		if answered != nil || !strings.Contains(refusal, attempt.says) {
			t.Errorf("%s: answered %v, refused with %q, want %q in it", name, answered, refusal, attempt.says)
		}
	}

	if logged := api.Entries(march7Wire); len(logged) != 0 {
		t.Fatalf("a refused call logged %v", logged)
	}
}

// TestUnconfirmed: a change Cronometer has no answer for is answered as one
// that may be made, with what to do before it is asked for again.
func TestUnconfirmed(t *testing.T) {
	t.Parallel()

	session, api := served(t)
	api.Fail = func(path string) bool { return path == "/api/v2/add_serving" }

	_, said := call(t, session, "add_entry", map[string]any{
		"foodId": cronometertest.OatsID, "measureId": cronometertest.OatsGramID, "amount": 10,
		"group": "Dinner", "date": march7, "time": "07:00",
	})

	for _, part := range []string{
		"did not say whether it made the change", "It may be done", "read what the account has before asking",
	} {
		if !strings.Contains(said, part) {
			t.Errorf("a change with no answer is answered %q, without %q", said, part)
		}
	}

	// Shares that were not set, and read as they were, are not to be read
	// again.
	api.Prefs["macroIndex"] = "6"
	api.Fail = func(path string) bool { return path == "/api/v2/set_pref" }

	if _, said = call(t, session, "set_macro_split", map[string]any{
		"proteinPct": 30, "carbsPct": 40, "fatPct": 30,
	}); !strings.Contains(said, "the shares are as they were") || strings.Contains(said, "may be done") ||
		strings.Contains(said, "did not say whether") {
		t.Errorf("shares read as they were are answered %q", said)
	}

	// A read that fails is asked again as it is.
	api.Fail = func(path string) bool { return path == "/api/v2/get_diary" }

	if _, said = call(t, session, "diary", map[string]any{"date": march7}); said == "" ||
		strings.Contains(said, "may be done") {
		t.Errorf("a read with no answer is answered %q", said)
	}
}
