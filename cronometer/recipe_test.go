package cronometer_test

// A recipe is a food made of others, kept with what 100 grams of it hold,
// which Cronometer does not work out (docs/design.md, "The rules"). On top
// of the rules the package promises:
//
//   - a recipe holds what its ingredients hold, by their weights;
//   - a food counted in servings is no ingredient;
//   - a change of ingredients moves the measure the recipe is counted
//     whole by, and its own measure when that was the whole recipe;
//   - a recipe is retired unless it is told to be deleted.

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

const cookedID = 7003

// cooked puts in the API a recipe the account made, of 300 grams, whose
// own measure weighs what is given.
func cooked(api *cronometertest.API, serving string) map[string]any {
	recipe := map[string]any{
		"id":               json.Number("7003"),
		"name":             "Porridge",
		"source":           "Custom",
		"retired":          false,
		"meal":             false,
		"comments":         "as mother made it",
		"defaultMeasureId": json.Number("910"),
		"measures": []any{
			map[string]any{
				"id":     json.Number("910"),
				"name":   "bowl",
				"amount": json.Number("1"),
				"value":  json.Number(serving),
				"type":   "Weight",
			},
			map[string]any{
				"id":     json.Number("911"),
				"name":   "g",
				"amount": json.Number("1"),
				"value":  json.Number("1"),
				"type":   "Weight",
			},
			map[string]any{
				"id":     json.Number("913"),
				"name":   "full recipe",
				"amount": json.Number("1"),
				"value":  json.Number("300"),
				"type":   "Weight",
			},
		},
		"translations": []any{
			map[string]any{"translationId": json.Number("3"), "name": "Porridge", "languageCode": "en"},
			map[string]any{"translationId": json.Number("4"), "name": "Bouillie", "languageCode": "fr"},
		},
		"ingredients": []any{
			map[string]any{
				"id":        json.Number("1"),
				"foodId":    json.Number("1001"),
				"grams":     json.Number("300"),
				"measureId": json.Number("11"),
			},
		},
		"nutrients": []any{map[string]any{"id": json.Number("208"), "amount": json.Number("380")}},
	}
	api.Custom[cookedID] = recipe

	return recipe
}

// weighs is what the measures of a food the API keeps weigh, by name.
func weighs(t *testing.T, api *cronometertest.API, id int64) string {
	t.Helper()

	weights := map[string]string{}

	measures, isList := api.Custom[id]["measures"].([]any)
	if !isList {
		t.Fatalf("food %d has measures %v", id, api.Custom[id]["measures"])
	}

	for _, given := range measures {
		measure, isObject := given.(map[string]any)
		if !isObject {
			t.Fatalf("a measure of food %d is %v", id, given)
		}

		weights[fmt.Sprint(measure["name"])] = fmt.Sprint(measure["value"])
	}

	return fmt.Sprint(weights)
}

// TestAddRecipe: a recipe is made by the rule's body: its ingredients each
// with the measure it is shown in and its name's id, what 100 grams of them
// all hold, and the four measures, its own first.
func TestAddRecipe(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	made(api)

	const cupsOnly = 3003

	// A food with no gram: a measure named as one, and weighing five.
	api.Foods[cupsOnly] = cronometertest.Food{
		ID: cupsOnly, Name: "Milk", DefaultMeasureID: 31,
		Measures: []cronometertest.Measure{
			{ID: 30, Name: "g", Type: "Weight", Amount: 5, Value: 5},
			{ID: 31, Name: "cup", Type: "Weight", Amount: 1, Value: 240},
		},
		Nutrients: map[int64]float64{cronometertest.Energy: 60, cronometertest.Protein: 3.3},
	}

	id, err := client.AddRecipe(t.Context(), cronometer.Recipe{
		Name: "Porridge", Serving: "bowl", Notes: "stir",
		Ingredients: []cronometer.Ingredient{
			{FoodID: cronometertest.OatsID, Grams: 150},
			{FoodID: madeID, Grams: 50},
			{FoodID: cupsOnly, Grams: 100},
			{FoodID: cronometertest.OatsID, Grams: 30, MeasureID: cronometertest.OatsCupID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	requests := api.Requests()

	sent := at[map[string]any](t, body(t, requests[len(requests)-1]), "data")

	// Each ingredient by its gram, or by the measure it proposes when it has
	// none, or by the one given.
	if fmt.Sprint(sent["ingredients"]) != "[map[foodId:1001 grams:150 id:0 measureId:11 translationId:501 value:150] "+
		"map[foodId:7001 grams:50 id:0 measureId:899 translationId:1 value:50] "+
		"map[foodId:3003 grams:100 id:0 measureId:31 translationId:0 value:100] "+
		"map[foodId:1001 grams:30 id:0 measureId:12 translationId:501 value:30]]" {
		t.Fatalf("ingredients: %v", sent["ingredients"])
	}

	// 330 grams: 180 of oats at 380 kcal, 50 of the food at 200, 100 of
	// milk at 60, for 100 grams of the whole.
	want := map[string]string{
		"208": "255.757576", "203": "11.121212", "204": "5.060606", "205": "43.151515", "291": "6.060606",
		"-203": "3.030303", "-204": "1.515152", "-205": "6.060606", "-1205": "5.454545", "601": "4.545455",
	}

	got := kept(t, api, id)
	for nutrient, amount := range want {
		if got[nutrient] != amount {
			t.Errorf("100 grams hold %s of %s, want %s", got[nutrient], nutrient, amount)
		}
	}

	if len(got) != len(want) {
		t.Errorf("100 grams hold %v", got)
	}

	if fmt.Sprint(sent["measures"]) != "[map[amount:1 id:0 name:bowl type:Weight value:330] "+
		"map[amount:1 id:0 name:g type:Weight value:1] map[amount:1 id:0 name:oz type:Weight value:28.3495231] "+
		"map[amount:1 id:0 name:full recipe type:Weight value:330]]" {
		t.Fatalf("measures: %v", sent["measures"])
	}

	if fmt.Sprintf("%v %v %v %v", sent["id"], sent["name"], sent["comments"], sent["properties"]) !=
		"0 Porridge stir map[advancedServingSize:false]" {
		t.Fatalf("sent %v", sent)
	}

	if _, has := sent["barcodes"]; has {
		t.Fatalf("a recipe was sent with barcodes: %v", sent)
	}

	// A serving of its own weight, and no notes.
	id, err = client.AddRecipe(t.Context(), cronometer.Recipe{
		Name: "Oats", Serving: "bowl", Grams: 40,
		Ingredients: []cronometer.Ingredient{{FoodID: cronometertest.OatsID, Grams: 100}},
	})
	if notes, has := api.Custom[id]["comments"]; err != nil || !has || notes != nil ||
		weighs(t, api, id) != "map[bowl:40 full recipe:100 g:1 oz:28.3495231]" {
		t.Fatalf("a recipe with a serving of its own: %v %v, %v", weighs(t, api, id), api.Custom[id]["comments"], err)
	}

	sentFoods := asked(api, "/api/v2/add_food")

	oats := []cronometer.Ingredient{{FoodID: cronometertest.OatsID, Grams: 100}}

	for name, bad := range map[string]cronometer.Recipe{
		"no name":                    {Name: " ", Serving: "bowl", Ingredients: oats},
		"no serving":                 {Name: "x", Ingredients: oats},
		"a serving below nothing":    {Name: "x", Serving: "bowl", Grams: -1, Ingredients: oats},
		"no ingredient":              {Name: "x", Serving: "bowl"},
		"an ingredient of no weight": {Name: "x", Serving: "bowl", Ingredients: []cronometer.Ingredient{{FoodID: cronometertest.OatsID}}},
		"a food that is none":        {Name: "x", Serving: "bowl", Ingredients: []cronometer.Ingredient{{FoodID: 9, Grams: 1}}},
		"a food counted in servings": {Name: "x", Serving: "bowl", Ingredients: []cronometer.Ingredient{{FoodID: cronometertest.StewID, Grams: 1}}},
	} {
		if _, err = client.AddRecipe(t.Context(), bad); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := asked(api, "/api/v2/add_food"); got != sentFoods {
		t.Fatalf("%d recipes that cannot be made were sent", got-sentFoods)
	}
}

// TestChangeRecipe: a recipe is changed as a food is, sent back whole. New
// ingredients take the place of the old, with what the recipe then holds;
// the measure it is counted whole by follows what they weigh, and so does
// its own measure when it was the whole recipe, and not otherwise.
func TestChangeRecipe(t *testing.T) {
	t.Parallel()

	half := []cronometer.Ingredient{{FoodID: cronometertest.OatsID, Grams: 100}, {FoodID: madeID, Grams: 100}}

	for name, attempt := range map[string]struct {
		serving string
		change  cronometer.RecipeChange
		weighs  string
		check   func(t *testing.T, recipe map[string]any, held map[string]string)
	}{
		"ingredients, of a recipe served whole": {
			"300",
			cronometer.RecipeChange{Ingredients: half},
			"map[bowl:200 full recipe:200 g:1]",
			func(t *testing.T, recipe map[string]any, held map[string]string) {
				t.Helper()

				if held["208"] != "290" || held["601"] != "15" || len(held) != 10 ||
					fmt.Sprint(recipe["ingredients"]) != "[map[foodId:1001 grams:100 id:0 measureId:11 translationId:501 "+
						"value:100] map[foodId:7001 grams:100 id:0 measureId:899 translationId:1 value:100]]" {
					t.Fatalf("the recipe holds %v, of %v", held, recipe["ingredients"])
				}
			},
		},
		"ingredients, of a recipe with a serving of its own": {
			"120", cronometer.RecipeChange{Ingredients: half}, "map[bowl:120 full recipe:200 g:1]", nil,
		},
		"ingredients and a serving": {
			"300", cronometer.RecipeChange{Ingredients: half, Grams: new(50.0)}, "map[bowl:50 full recipe:200 g:1]", nil,
		},
		"a serving": {
			"300",
			cronometer.RecipeChange{Grams: new(75.0)},
			"map[bowl:75 full recipe:300 g:1]",
			func(t *testing.T, recipe map[string]any, held map[string]string) {
				t.Helper()

				if held["208"] != "380" || len(held) != 1 || len(objectsOf(t, recipe, "ingredients")) != 1 {
					t.Fatalf("a serving alone changed what the recipe holds: %v", recipe)
				}
			},
		},
		"a name and notes": {
			"300",
			cronometer.RecipeChange{Name: new("Gruel"), Notes: new("")},
			"map[bowl:300 full recipe:300 g:1]",
			func(t *testing.T, recipe map[string]any, _ map[string]string) {
				t.Helper()

				if fmt.Sprintf("%v|%v|%v", recipe["name"], recipe["comments"], recipe["translations"]) !=
					"Gruel||[map[languageCode:en name:Gruel translationId:3] map[languageCode:fr name:Bouillie "+
						"translationId:4]]" {
					t.Fatalf("the recipe: %v", recipe)
				}
			},
		},
	} {
		client, api := connected(t)
		made(api)
		cooked(api, attempt.serving)

		if err := client.ChangeRecipe(t.Context(), cookedID, attempt.change); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if got := weighs(t, api, cookedID); got != attempt.weighs {
			t.Errorf("%s: the measures weigh %s, want %s", name, got, attempt.weighs)
		}

		if recipe := api.Custom[cookedID]; recipe["id"] != json.Number("7003") {
			t.Errorf("%s: the recipe was kept as %v", name, recipe["id"])
		}

		if attempt.check != nil {
			attempt.check(t, api.Custom[cookedID], kept(t, api, cookedID))
		}
	}
}

// objectsOf is a list of a food the API keeps, or the test fails.
func objectsOf(t *testing.T, food map[string]any, key string) []any {
	t.Helper()

	list, isList := food[key].([]any)
	if !isList {
		t.Fatalf("%s is %v, want a list", key, food[key])
	}

	return list
}

// TestChangeRecipeRefused: what is no change, and what is not a recipe of
// the account's to change that way, send no food.
func TestChangeRecipeRefused(t *testing.T) {
	t.Parallel()

	const (
		wholeID   = 7004
		servedID  = 7005
		mealID    = 7006
		bareID    = 7007
		oatsGrams = 100
	)

	client, api := connected(t)
	made(api)
	cooked(api, "300")

	oats := []cronometer.Ingredient{{FoodID: cronometertest.OatsID, Grams: oatsGrams}}

	// A recipe whose own measure is the one it is counted whole by.
	whole := cooked(api, "300")
	whole["id"], whole["defaultMeasureId"] = json.Number("7004"), json.Number("913")
	api.Custom[wholeID] = whole

	// One counted in servings.
	served := cooked(api, "300")
	served["id"] = json.Number("7005")
	served["measures"] = []any{map[string]any{"id": json.Number("910"), "name": "serving", "type": "Recipe"}}
	api.Custom[servedID] = served

	meal := cooked(api, "300")
	meal["id"], meal["meal"] = json.Number("7006"), true
	api.Custom[mealID] = meal

	// One with no measure of its own.
	bare := cooked(api, "300")
	bare["id"], bare["defaultMeasureId"] = json.Number("7007"), json.Number("999")
	api.Custom[bareID] = bare

	cooked(api, "300")

	for name, attempt := range map[string]struct {
		food   int64
		change cronometer.RecipeChange
	}{
		"nothing":                    {cookedID, cronometer.RecipeChange{}},
		"no name":                    {cookedID, cronometer.RecipeChange{Name: new(" ")}},
		"a serving of no weight":     {cookedID, cronometer.RecipeChange{Grams: new(0.0)}},
		"an ingredient that is none": {cookedID, cronometer.RecipeChange{Ingredients: []cronometer.Ingredient{{FoodID: 9, Grams: 1}}}},
		"a recipe made of itself": {cookedID, cronometer.RecipeChange{Ingredients: []cronometer.Ingredient{
			{FoodID: cronometertest.OatsID, Grams: 1}, {FoodID: cookedID, Grams: 1},
		}}},
		"a food that is no recipe":         {madeID, cronometer.RecipeChange{Name: new("x")}},
		"a food of Cronometer's":           {cronometertest.OatsID, cronometer.RecipeChange{Name: new("x")}},
		"a saved meal":                     {mealID, cronometer.RecipeChange{Name: new("x")}},
		"the whole recipe weighed":         {wholeID, cronometer.RecipeChange{Grams: new(50.0)}},
		"a serving where there is none":    {bareID, cronometer.RecipeChange{Grams: new(50.0)}},
		"ingredients, counted in servings": {servedID, cronometer.RecipeChange{Ingredients: oats}},
		"a serving, counted in servings":   {servedID, cronometer.RecipeChange{Grams: new(50.0)}},
	} {
		if err := client.ChangeRecipe(
			t.Context(),
			attempt.food,
			attempt.change,
		); !errors.Is(
			err,
			cronometer.ErrArgument,
		) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := asked(api, "/api/v2/add_food"); got != 0 {
		t.Fatalf("%d recipes were sent", got)
	}

	// What is changed of them all the same: a name, whatever the recipe is
	// counted in, and the whole recipe weighed as it weighs.
	if err := client.ChangeRecipe(t.Context(), servedID, cronometer.RecipeChange{Name: new("x")}); err != nil {
		t.Fatalf("a name, of a recipe counted in servings: %v", err)
	}

	if err := client.ChangeRecipe(t.Context(), wholeID, cronometer.RecipeChange{Grams: new(300.0)}); err != nil {
		t.Fatalf("the whole recipe weighed as it weighs: %v", err)
	}

	if err := client.ChangeRecipe(t.Context(), wholeID, cronometer.RecipeChange{Ingredients: oats}); err != nil ||
		weighs(t, api, wholeID) != "map[bowl:300 full recipe:100 g:1]" {
		t.Fatalf("ingredients, of a recipe served by the whole: %v %v", weighs(t, api, wholeID), err)
	}
}

// TestRemoveRecipe: a recipe is retired, and the diary keeps it, unless it
// is told to be deleted: then the route is not told to retire it. A food
// that is no recipe is not sent to the route.
func TestRemoveRecipe(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	made(api)
	cooked(api, "300")
	api.Log(march7Wire, map[string]any{"foodId": cookedID, "measureId": 910, "grams": 100})

	if err := client.RemoveRecipe(t.Context(), cookedID, false); err != nil {
		t.Fatal(err)
	}

	requests := api.Requests()

	sent := body(t, requests[len(requests)-1])
	if sent["id"] != json.Number("7003") || sent["retire"] != true || api.Custom[cookedID]["retired"] != true ||
		len(api.Entries(march7Wire)) != 1 {
		t.Fatalf("retired: sent %v, kept %v, in the diary %v", sent, api.Custom[cookedID], api.Entries(march7Wire))
	}

	if err := client.RemoveRecipe(t.Context(), cookedID, true); err != nil {
		t.Fatal(err)
	}

	requests = api.Requests()

	sent = body(t, requests[len(requests)-1])
	if _, told := sent["retire"]; told || len(api.Custom) != 1 || len(api.Entries(march7Wire)) != 0 {
		t.Fatalf("deleted: sent %v, kept %v, in the diary %v", sent, api.Custom, api.Entries(march7Wire))
	}

	// A recipe that is another's, as Cronometer's own are.
	const sharedID = 7008

	shared := cooked(api, "300")
	shared["id"], shared["source"] = json.Number("7008"), "Community"
	api.Custom[sharedID] = shared

	for name, food := range map[string]int64{
		"a food that is no recipe": madeID, "a food of Cronometer's": cronometertest.OatsID, "a recipe of another's": sharedID,
	} {
		for _, forever := range []bool{false, true} {
			if err := client.RemoveRecipe(t.Context(), food, forever); !errors.Is(err, cronometer.ErrArgument) {
				t.Errorf("%s, forever %t: %v", name, forever, err)
			}
		}
	}

	if got := asked(api, "/api/v2/del_food"); got != 2 {
		t.Fatalf("the route was asked %d times, want 2", got)
	}
}

// TestRemoveRecipeAnswered: a removal is made when Cronometer says so in
// its own word; whatever else it answers is ErrAnswer.
func TestRemoveRecipeAnswered(t *testing.T) {
	t.Parallel()

	for name, answer := range map[string]map[string]any{
		"nothing":      {},
		"another word": {"result": "ERROR"},
		"no word":      {"result": nil},
	} {
		for _, forever := range []bool{false, true} {
			client, api := connected(t)
			cooked(api, "300")
			api.DeletionAnswers = answer

			if err := client.RemoveRecipe(t.Context(), cookedID, forever); !errors.Is(err, cronometer.ErrAnswer) {
				t.Errorf("a removal answered %s, forever %t: %v", name, forever, err)
			}
		}
	}
}

// TestForget: foods are taken out of those logged lately by the rule's
// body, at its revision.
func TestForget(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Recent = []cronometertest.Remembered{
		{FoodID: cronometertest.OatsID, MeasureID: cronometertest.OatsCupID, Grams: 80, Count: 5},
		{FoodID: cronometertest.StewID, MeasureID: cronometertest.StewServingID, Grams: 1, Count: 9},
	}

	if err := client.Forget(t.Context(), cronometertest.StewID, 9); err != nil {
		t.Fatal(err)
	}

	requests := api.Requests()

	sent := body(t, requests[len(requests)-1])
	if fmt.Sprintf(
		"%v %v",
		sent["servingFoodIds"],
		at[map[string]any](t, sent, "config")["call_version"],
	) != "[2002 9] 2" ||
		len(api.Recent) != 1 ||
		api.Recent[0].FoodID != cronometertest.OatsID {
		t.Fatalf("sent %v, remembered %v", sent, api.Recent)
	}

	if err := client.Forget(t.Context()); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("no food: %v", err)
	}
}
