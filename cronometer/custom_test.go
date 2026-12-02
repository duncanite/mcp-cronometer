package cronometer_test

// A food the account makes is kept by what 100 grams of it hold, and is
// changed by sending it back whole (docs/design.md, "The rules"). On top of
// the rules the package promises:
//
//   - what is given for one serving is kept for 100 grams, to the
//     hundredth, and the nutrients that follow from others follow them;
//   - a change keeps every field of the food it does not name;
//   - a food that is not the account's own, and a recipe, are not changed;
//   - a barcode whose last digit does not check the others is refused;
//   - two changes of one food do not undo one another.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

const madeID = 7001

// made puts in the API a food the account made, as the API keeps one: 100
// grams of it hold what is written, and its own measure weighs 50.
func made(api *cronometertest.API) map[string]any {
	food := map[string]any{
		"id": json.Number("7001"), "name": "Test Food", "source": "Custom", "owner": json.Number("4242"),
		"retired": false, "labelType": "AMERICAN_2016", "barcodes": []any{}, "meal": false,
		"defaultMeasureId": json.Number("900"),
		"measures": []any{
			map[string]any{
				"id":     json.Number("899"),
				"name":   "g",
				"amount": json.Number("1"),
				"value":  json.Number("1"),
				"type":   "Weight",
			},
			map[string]any{
				"id": json.Number("900"), "name": "serving", "amount": json.Number("4"), "value": json.Number("50"),
				"type": "Weight", "hidden": false,
			},
		},
		"translations": []any{
			map[string]any{"translationId": json.Number("1"), "name": "Test Food", "languageCode": "en"},
			map[string]any{"translationId": json.Number("2"), "name": "Aliment", "languageCode": "fr"},
		},
		"nutrients": []any{
			map[string]any{"id": json.Number("208"), "amount": json.Number("200"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("203"), "amount": json.Number("20"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("204"), "amount": json.Number("10"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("205"), "amount": json.Number("40"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("291"), "amount": json.Number("4"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("-203"), "amount": json.Number("20"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("-204"), "amount": json.Number("10"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("-205"), "amount": json.Number("40"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("-1205"), "amount": json.Number("36"), "type": "PRIMARY"},
			map[string]any{"id": json.Number("601"), "amount": json.Number("30"), "type": "PRIMARY"},
		},
	}
	api.Custom[madeID] = food

	return food
}

// kept is what 100 grams of a food the API keeps hold, by nutrient.
func kept(t *testing.T, api *cronometertest.API, id int64) map[string]string {
	t.Helper()

	amounts := map[string]string{}

	nutrients, isList := api.Custom[id]["nutrients"].([]any)
	if !isList {
		t.Fatalf("food %d has nutrients %v", id, api.Custom[id]["nutrients"])
	}

	for _, given := range nutrients {
		nutrient, isObject := given.(map[string]any)
		if !isObject {
			t.Fatalf("a nutrient of food %d is %v", id, given)
		}

		amounts[fmt.Sprint(nutrient["id"])] = fmt.Sprint(nutrient["amount"])
	}

	return amounts
}

// own is the food's own measure, as the API keeps it, as text.
func own(t *testing.T, api *cronometertest.API) string {
	t.Helper()

	measures, isList := api.Custom[madeID]["measures"].([]any)
	if !isList || len(measures) != 2 {
		t.Fatalf("the food has measures %v", api.Custom[madeID]["measures"])
	}

	return fmt.Sprint(measures[1])
}

// TestNutrients: the account's catalogue, by id.
func TestNutrients(t *testing.T) {
	t.Parallel()

	client, _ := connected(t)

	got, err := client.Nutrients(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if fmt.Sprint(got) != "[{203 Protein g Protein} {204 Fat g Lipids} {205 Carbs g Carbohydrates} "+
		"{208 Energy kcal General}]" {
		t.Fatalf("nutrients: %v", got)
	}
}

// TestAddFood: a food is made by the rule's body: what a serving holds is
// kept for 100 grams, to the hundredth; the eight nutrients a food always
// has are there, and those that follow from them; its own measure leads.
func TestAddFood(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	id, err := client.AddFood(t.Context(), cronometer.CustomFood{
		Name: "Oat bar", Serving: "bar", Grams: 40,
		Nutrients: map[int64]float64{
			cronometer.NutrientEnergy: 150, cronometer.NutrientProtein: 4.0501, cronometer.NutrientFat: 6,
			cronometer.NutrientCarbs: 20, cronometer.NutrientFiber: 3, 601: 12,
		},
		Barcodes: []string{"0 49000 05010 3", "049000050103", "9638-5074"},
	})
	if err != nil {
		t.Fatal(err)
	}

	requests := api.Requests()

	sent := at[map[string]any](t, body(t, requests[len(requests)-1]), "data")

	want := map[string]string{
		"208": "375", "203": "10.13", "204": "15", "205": "50", "291": "7.5", "269": "0", "307": "0", "606": "0",
		"601": "30", "-203": "10.13", "-204": "15", "-205": "50", "-221": "0", "-1205": "42.5",
	}
	if got := kept(t, api, id); !maps.Equal(got, want) {
		t.Fatalf("100 grams hold %v, want %v", got, want)
	}

	if fmt.Sprint(sent["measures"]) != "[map[amount:1 id:0 name:bar type:Weight value:40] "+
		"map[amount:1 id:0 name:g type:Weight value:1] map[amount:1 id:0 name:oz type:Weight value:28.3495231]]" {
		t.Fatalf("measures: %v", sent["measures"])
	}

	if fmt.Sprintf("%v %v %v %v %v", sent["id"], sent["name"], sent["barcodes"], sent["labelType"],
		sent["defaultMeasureId"]) != "0 Oat bar [049000050103 96385074] AMERICAN_2016 0" {
		t.Fatalf("sent %v", sent)
	}

	for _, field := range []string{"owner", "retired", "source", "comments", "alternateId"} {
		if value, has := sent[field]; !has || value != nil {
			t.Errorf("%s was sent as %v, want null", field, value)
		}
	}

	if id != 81460655 {
		t.Fatalf("the id answered is %d", id)
	}

	// Fiber over carbohydrates leaves no carbohydrates that are no fiber.
	id, err = client.AddFood(t.Context(), cronometer.CustomFood{
		Name: "Bran", Serving: "spoon", Grams: 100,
		Nutrients: map[int64]float64{cronometer.NutrientCarbs: 5, cronometer.NutrientFiber: 9},
	})
	if err != nil || kept(t, api, id)["-1205"] != "0" {
		t.Fatalf("fiber over carbohydrates: %v %v", kept(t, api, id), err)
	}

	made := asked(api, "/api/v2/add_food")

	for name, bad := range map[string]cronometer.CustomFood{
		"no name":                 {Name: " ", Serving: "bar", Grams: 40},
		"no serving":              {Name: "x", Serving: "", Grams: 40},
		"no weight":               {Name: "x", Serving: "bar"},
		"an endless weight":       {Name: "x", Serving: "bar", Grams: math.Inf(1)},
		"less than nothing":       {Name: "x", Serving: "bar", Grams: 40, Nutrients: map[int64]float64{208: -1}},
		"no number":               {Name: "x", Serving: "bar", Grams: 40, Nutrients: map[int64]float64{208: math.NaN()}},
		"a nutrient that follows": {Name: "x", Serving: "bar", Grams: 40, Nutrients: map[int64]float64{-1205: 1}},
		"protein twice":           {Name: "x", Serving: "bar", Grams: 40, Nutrients: map[int64]float64{-203: 1}},
		"a barcode misread":       {Name: "x", Serving: "bar", Grams: 40, Barcodes: []string{"4006381333932"}},
	} {
		if _, err = client.AddFood(t.Context(), bad); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := asked(api, "/api/v2/add_food"); got != made {
		t.Fatalf("%d foods that cannot be made were sent", got-made)
	}
}

// TestBarcodes: the codes a scanner reads are kept by their digits, each
// once; one whose last digit does not check the others, and what is no
// code, are refused.
func TestBarcodes(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	for written, want := range map[string]string{
		"4006381333931":    "4006381333931",  // EAN-13
		"602652270284":     "602652270284",   // UPC-A
		"0 49000 05010 3":  "049000050103",   // UPC-A, as a label prints it
		"9638-5074":        "96385074",       // EAN-8
		"04252614":         "04252614",       // UPC-E, short for 042100005264
		"01234531":         "01234531",       // UPC-E, short for 012300000451
		"01234543":         "01234543",       // UPC-E, short for 012340000053
		"01234565":         "01234565",       // UPC-E, short for 012345000065
		"10012345678902":   "10012345678902", // GTIN-14
		"01234523":         "01234523",       // UPC-E, short for 012200003453
		"9638\u00a05074\n": "96385074",       // the space of a page, and the end of a line
		"60265227024":      "",               // eleven digits, the last checking the others
		"4006381333932":    "",               // EAN-13, its last digit one off
		"602652270285":     "",               // UPC-A, its last digit one off
		"04252615":         "",               // neither an EAN-8 nor a UPC-E
		"24252618":         "",               // a UPC-E's digit, and a UPC-E starts with 0 or 1
		"01234566":         "",
		"":                 "",
		"12345":            "",
		// A letter that weighs as the digit it stands in for does.
		"4006G81333931": "",
		"400638133393a": "",
		"４００６３８１３３３９３１":     "", // digits, and not the ones a code is made of
		"40063813339310000": "",
	} {
		id, err := client.AddFood(t.Context(), cronometer.CustomFood{
			Name: "x", Serving: "bar", Grams: 40, Barcodes: []string{written},
		})

		switch {
		case want == "" && !errors.Is(err, cronometer.ErrArgument):
			t.Errorf("the code %q: %v", written, err)
		case want != "" && (err != nil || fmt.Sprint(api.Custom[id]["barcodes"]) != "["+want+"]"):
			t.Errorf("the code %q: kept %v, %v, want %s", written, api.Custom[id]["barcodes"], err, want)
		}
	}
}

// TestChangeFood: a change is the food sent back whole under its id, with
// what changed and nothing else: what Cronometer said beside the food is
// left out, and every field the change does not name is as it came.
func TestChangeFood(t *testing.T) {
	t.Parallel()

	for name, attempt := range map[string]struct {
		change cronometer.FoodChange
		check  func(t *testing.T, api *cronometertest.API)
	}{
		"a name, in the language it was in": {
			cronometer.FoodChange{Name: new("Renamed")},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				food := api.Custom[madeID]
				if fmt.Sprintf("%v %v", food["name"], food["translations"]) != "Renamed [map[languageCode:en name:Renamed "+
					"translationId:1] map[languageCode:fr name:Aliment translationId:2]]" ||
					food["retired"] != false || food["owner"] != json.Number("4242") ||
					kept(t, api, madeID)["601"] != "30" ||
					own(t, api) != "map[amount:4 hidden:false id:900 name:serving type:Weight value:50]" {
					t.Fatalf("the food: %v", food)
				}
			},
		},
		"nutrients, for the serving the food has": {
			cronometer.FoodChange{Nutrients: map[int64]float64{cronometer.NutrientEnergy: 150, cronometer.NutrientSodium: 30.126}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				got := kept(t, api, madeID)
				if got["208"] != "300" || got["307"] != "60.25" || got["203"] != "20" || got["-203"] != "20" ||
					got["-1205"] != "36" || len(got) != 11 {
					t.Fatalf("100 grams hold %v", got)
				}
			},
		},
		"nutrients others follow from": {
			cronometer.FoodChange{Nutrients: map[int64]float64{
				cronometer.NutrientProtein: 12, cronometer.NutrientFat: 3, cronometer.NutrientCarbs: 30, cronometer.NutrientFiber: 5,
			}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				got := kept(t, api, madeID)
				if got["203"] != "24" || got["-203"] != "24" || got["204"] != "6" || got["-204"] != "6" ||
					got["205"] != "60" || got["-205"] != "60" || got["291"] != "10" || got["-1205"] != "50" {
					t.Fatalf("100 grams hold %v", got)
				}
			},
		},
		"carbohydrates alone": {
			cronometer.FoodChange{Nutrients: map[int64]float64{cronometer.NutrientCarbs: 30}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := kept(t, api, madeID); got["205"] != "60" || got["-205"] != "60" || got["-1205"] != "56" {
					t.Fatalf("100 grams hold %v", got)
				}
			},
		},
		"a weight alone": {
			cronometer.FoodChange{Grams: new(80.0)},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				// One of it, whatever it was so many of.
				if got := own(t, api); got != "map[amount:1 hidden:false id:900 name:serving type:Atomic value:80]" ||
					kept(t, api, madeID)["208"] != "200" {
					t.Fatalf("the measure: %s, 100 grams hold %v", got, kept(t, api, madeID))
				}
			},
		},
		"fiber alone": {
			cronometer.FoodChange{Nutrients: map[int64]float64{cronometer.NutrientFiber: 10}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := kept(t, api, madeID); got["291"] != "20" || got["-1205"] != "20" || got["-205"] != "40" {
					t.Fatalf("100 grams hold %v", got)
				}
			},
		},
		"fiber over the carbohydrates": {
			cronometer.FoodChange{Nutrients: map[int64]float64{cronometer.NutrientFiber: 30}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := kept(t, api, madeID); got["-1205"] != "0" {
					t.Fatalf("100 grams hold %v", got)
				}
			},
		},
		"a weight, and what the serving then holds": {
			cronometer.FoodChange{Grams: new(200.0), Nutrients: map[int64]float64{cronometer.NutrientEnergy: 150}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := kept(t, api, madeID); got["208"] != "75" || got["203"] != "20" ||
					own(t, api) != "map[amount:1 hidden:false id:900 name:serving type:Atomic value:200]" {
					t.Fatalf("100 grams hold %v, in %s", got, own(t, api))
				}
			},
		},
		"a name that starts with how many": {
			cronometer.FoodChange{Serving: new(" 2 cookies")},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := own(t, api); got != "map[amount:2 hidden:false id:900 name:cookies type:Atomic value:50]" {
					t.Fatalf("the measure: %s", got)
				}
			},
		},
		"a name alone": {
			cronometer.FoodChange{Serving: new("bar")},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := own(t, api); got != "map[amount:4 hidden:false id:900 name:bar type:Weight value:50]" {
					t.Fatalf("the measure: %s", got)
				}
			},
		},
		"how many, over the name's own": {
			cronometer.FoodChange{Serving: new("2 cookies"), Quantity: new(3.0)},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := own(t, api); got != "map[amount:3 hidden:false id:900 name:cookies type:Atomic value:50]" {
					t.Fatalf("the measure: %s", got)
				}
			},
		},
		"a name that starts with nothing of it": {
			cronometer.FoodChange{Serving: new("0 sugar bar")},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := own(t, api); got != "map[amount:4 hidden:false id:900 name:0 sugar bar type:Weight value:50]" {
					t.Fatalf("the measure: %s", got)
				}
			},
		},
		"barcodes, in place of those it had": {
			cronometer.FoodChange{Barcodes: &[]string{"9638-5074"}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if got := fmt.Sprint(api.Custom[madeID]["barcodes"]); got != "[96385074]" {
					t.Fatalf("barcodes: %s", got)
				}
			},
		},
		"no barcode": {
			cronometer.FoodChange{Barcodes: &[]string{}},
			func(t *testing.T, api *cronometertest.API) {
				t.Helper()

				if codes, isList := api.Custom[madeID]["barcodes"].([]any); !isList || len(codes) != 0 {
					t.Fatalf("barcodes: %v", api.Custom[madeID]["barcodes"])
				}
			},
		},
	} {
		client, api := connected(t)
		made(api)["barcodes"] = []any{"4006381333931"}

		if err := client.ChangeFood(t.Context(), madeID, attempt.change); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		requests := api.Requests()

		sent := at[map[string]any](t, body(t, requests[len(requests)-1]), "data")
		if _, said := sent["messages"]; said || sent["id"] != json.Number("7001") {
			t.Fatalf("%s: sent %v", name, sent)
		}

		attempt.check(t, api)
	}
}

// TestChangeFoodRefused: what is no change, and a food that is not the
// account's to change, send no food; a change answered for another food is
// ErrAnswer.
func TestChangeFoodRefused(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	made(api)

	const recipeID = 7002

	api.Custom[recipeID] = map[string]any{
		"id": json.Number("7002"), "name": "Stew", "source": "Custom",
		"ingredients": []any{map[string]any{"foodId": json.Number("1001"), "grams": json.Number("100")}},
	}

	for name, attempt := range map[string]struct {
		food   int64
		change cronometer.FoodChange
		class  error
	}{
		"nothing":                 {madeID, cronometer.FoodChange{}, cronometer.ErrArgument},
		"no name":                 {madeID, cronometer.FoodChange{Name: new("")}, cronometer.ErrArgument},
		"no serving name":         {madeID, cronometer.FoodChange{Serving: new(" ")}, cronometer.ErrArgument},
		"no weight":               {madeID, cronometer.FoodChange{Grams: new(0.0)}, cronometer.ErrArgument},
		"none of it":              {madeID, cronometer.FoodChange{Quantity: new(-1.0)}, cronometer.ErrArgument},
		"a nutrient that follows": {madeID, cronometer.FoodChange{Nutrients: map[int64]float64{-205: 1}}, cronometer.ErrArgument},
		"a barcode misread":       {madeID, cronometer.FoodChange{Barcodes: &[]string{"12345"}}, cronometer.ErrArgument},
		"a food of Cronometer's":  {cronometertest.OatsID, cronometer.FoodChange{Name: new("x")}, cronometer.ErrArgument},
		"a recipe":                {recipeID, cronometer.FoodChange{Name: new("x")}, cronometer.ErrArgument},
		"a food that is none":     {9, cronometer.FoodChange{Name: new("x")}, cronometer.ErrRefused},
	} {
		if err := client.ChangeFood(t.Context(), attempt.food, attempt.change); !errors.Is(err, attempt.class) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := asked(api, "/api/v2/add_food"); got != 0 {
		t.Fatalf("%d foods were sent", got)
	}

	if err := client.RetireFood(t.Context(), recipeID); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("a recipe retired as a food: %v", err)
	}

	if err := client.RetireFood(t.Context(), cronometertest.OatsID); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("a food of Cronometer's retired: %v", err)
	}

	api.FoodAnswers = 12

	if err := client.ChangeFood(
		t.Context(),
		madeID,
		cronometer.FoodChange{Name: new("x")},
	); !errors.Is(
		err,
		cronometer.ErrAnswer,
	) {
		t.Fatalf("a change answered for another food: %v", err)
	}
}

// TestFoodNotTheOneAsked: a food Cronometer gives under another id than
// the one asked for is not changed in its place.
func TestFoodNotTheOneAsked(t *testing.T) {
	t.Parallel()

	client := cronometer.New(account(), cronometer.Options{HTTP: &http.Client{Transport: answering{
		status: http.StatusOK, answer: []byte(`{"id":2,"sessionKey":"k","source":"Custom","name":"Another"}`),
	}}})

	if err := client.ChangeFood(
		t.Context(),
		1,
		cronometer.FoodChange{Name: new("x")},
	); !errors.Is(
		err,
		cronometer.ErrArgument,
	) {
		t.Fatalf("a change of food 1, answered with food 2: %v", err)
	}

	if err := client.ChangeFood(t.Context(), 2, cronometer.FoodChange{Name: new("x")}); err != nil {
		t.Fatalf("a change of food 2, answered with food 2: %v", err)
	}
}

// held is a transport that keeps the requests of one route waiting until
// it is told to let them go, and says when one arrived.
type held struct {
	through http.RoundTripper
	route   string
	arrived chan struct{}
	release chan struct{}
}

func (h held) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Path == h.route {
		h.arrived <- struct{}{}

		<-h.release
	}

	return h.through.RoundTrip(request)
}

// TestFoodChangeWaitsNoLongerThanAsked: a change that waits for another
// stops waiting when its caller gives up, with the caller's own error, and
// the change it waited for is made.
func TestFoodChangeWaitsNoLongerThanAsked(t *testing.T) {
	t.Parallel()

	api := cronometertest.New()
	t.Cleanup(api.Close)

	slow := held{
		through: api.Client().Transport, route: "/api/v2/get_food",
		arrived: make(chan struct{}, 1), release: make(chan struct{}),
	}
	client := cronometer.New(account(), cronometer.Options{BaseURL: api.URL, HTTP: &http.Client{Transport: slow}})
	made(api)

	first := make(chan error, 1)

	go func() { first <- client.ChangeFood(t.Context(), madeID, cronometer.FoodChange{Name: new("First")}) }()

	// The first change has its turn, and is reading the food.
	<-slow.arrived

	soon, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	started := time.Now()

	err := client.RetireFood(soon, madeID)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
		t.Fatalf("a change that waited %s for another: %v", time.Since(started), err)
	}

	close(slow.release)

	if err = <-first; err != nil || api.Custom[madeID]["name"] != "First" || api.Custom[madeID]["retired"] != false {
		t.Fatalf("the change waited for: %v, the food %v", err, api.Custom[madeID])
	}
}

// TestRetireFood: a food retired is the food sent back whole, retired.
func TestRetireFood(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	made(api)

	if err := client.RetireFood(t.Context(), madeID); err != nil {
		t.Fatal(err)
	}

	food := api.Custom[madeID]
	if food["retired"] != true || food["name"] != "Test Food" || kept(t, api, madeID)["601"] != "30" ||
		len(kept(t, api, madeID)) != 10 {
		t.Fatalf("the food: %v", food)
	}

	if found, err := client.Search(t.Context(), "test food"); err != nil || len(found) != 0 {
		t.Fatalf("a retired food is found: %v %v", found, err)
	}
}

// TestFoodChangesOneAtATime: changes of one food made at once are each
// kept: a change is the food read and sent back whole, and two that cross
// would undo one another.
func TestFoodChangesOneAtATime(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	made(api)

	const changes = 24

	var wait sync.WaitGroup

	for number := range changes {
		wait.Go(func() {
			err := client.ChangeFood(t.Context(), madeID, cronometer.FoodChange{
				Nutrients: map[int64]float64{int64(1000 + number): 1},
			})
			if err != nil {
				t.Error(err)
			}
		})
	}

	wait.Wait()

	got := kept(t, api, madeID)

	missing := slices.DeleteFunc(slices.Collect(func(yield func(int) bool) {
		for number := range changes {
			if !yield(1000 + number) {
				return
			}
		}
	}), func(id int) bool { return got[strconv.Itoa(id)] == "2" })

	if len(missing) != 0 {
		t.Fatalf("the changes of %v were undone", missing)
	}
}
