package cronometer

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// recipeMeasure is the type of a measure that counts servings of a recipe
// where every other counts grams.
const recipeMeasure = "Recipe"

// Hit is one food a search found.
type Hit struct {
	ID     int64
	Name   string
	Source string
	// MeasureID and Measure are the measure the search proposes for it.
	MeasureID int64
	Measure   string
}

// Measure is one way a food is counted: a cup, a slice, a gram.
type Measure struct {
	ID   int64
	Name string
	// Quantity is how many of Name one measure is, 2 for "2 cookies".
	Quantity float64
	// Grams is what one measure weighs. Zero for a measure of servings.
	Grams float64
	// Servings is whether the measure counts servings of a recipe: an
	// amount of the food under it is a number of servings, not of grams.
	Servings bool
}

// Nutrient is one nutrient of the account's catalogue.
type Nutrient struct {
	ID       int64
	Name     string
	Unit     string
	Category string
}

// Content is how much of a nutrient something holds, in the nutrient's
// unit.
type Content struct {
	Nutrient

	Amount float64
}

// Food is a food as Cronometer has it.
type Food struct {
	ID     int64
	Name   string
	Source string
	// DefaultMeasureID is the measure Cronometer proposes; one of Measures.
	DefaultMeasureID int64
	Measures         []Measure
	// Nutrients is what 100 grams of the food hold, or one serving of a
	// food whose measures count servings.
	Nutrients []Content
	// Ingredients is what a recipe is made of; none for any other food, and
	// for a recipe Cronometer gave without them.
	Ingredients []Ingredient

	// translation is the id of the food's name, which a recipe keeps of
	// each ingredient; zero for a food that has none.
	translation int64
}

// measureAnswer is a measure on the wire.
type measureAnswer struct {
	ID     int64    `json:"id"`
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Amount *float64 `json:"amount"`
	Value  float64  `json:"value"`
}

// amountAnswer is how much of a nutrient, by its id, on the wire.
type amountAnswer struct {
	ID     int64   `json:"id"`
	Amount float64 `json:"amount"`
}

// translationAnswer is a name of a food, in a language, on the wire.
type translationAnswer struct {
	TranslationID int64 `json:"translationId"`
}

// ingredientAnswer is an ingredient of a recipe on the wire.
type ingredientAnswer struct {
	FoodID    int64   `json:"foodId"`
	Grams     float64 `json:"grams"`
	MeasureID int64   `json:"measureId"`
}

// foodAnswer is a food on the wire.
type foodAnswer struct {
	ID               int64               `json:"id"`
	Name             string              `json:"name"`
	Source           string              `json:"source"`
	DefaultMeasureID int64               `json:"defaultMeasureId"`
	Measures         []measureAnswer     `json:"measures"`
	Nutrients        []amountAnswer      `json:"nutrients"`
	Translations     []translationAnswer `json:"translations"`
	Ingredients      []ingredientAnswer  `json:"ingredients"`
}

// hitAnswer is a food a search found, on the wire.
type hitAnswer struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	MeasureID   int64  `json:"measureId"`
	MeasureName string `json:"measureDisplayName"`
}

// nutrientAnswer is a nutrient of the catalogue on the wire.
type nutrientAnswer struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Category string `json:"category"`
}

// Search is the foods Cronometer finds for a query, best first.
func (c *Client) Search(ctx context.Context, query string) ([]Hit, error) {
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("%w: an empty query", ErrArgument)
	}

	var answer struct {
		Foods []hitAnswer `json:"foods"`
	}

	err := c.call(ctx, "/api/v2/find_food", firstRevision, map[string]any{
		"query":   query,
		"tab":     "ALL",
		"sources": []string{"All"},
		"config":  map[string]any{"newSearch": true, "newSpellcheck": true},
	}, &answer)
	if err != nil {
		return nil, err
	}

	hits := make([]Hit, 0, len(answer.Foods))
	for _, found := range answer.Foods {
		hits = append(hits, Hit{
			ID:        found.ID,
			Name:      found.Name,
			Source:    found.Source,
			MeasureID: found.MeasureID,
			Measure:   found.MeasureName,
		})
	}

	return hits, nil
}

// Food is the food of that id, with its measures and its nutrients.
func (c *Client) Food(ctx context.Context, foodID int64) (Food, error) {
	foods, err := c.foods(ctx, []int64{foodID})
	if err != nil {
		return Food{}, err
	}

	food, ok := foods[foodID]
	if !ok {
		return Food{}, fmt.Errorf("%w: no food %d", ErrArgument, foodID)
	}

	return food, nil
}

// foods is the foods of those ids, by id. One Cronometer does not return is
// not in the map.
func (c *Client) foods(ctx context.Context, ids []int64) (map[int64]Food, error) {
	if len(ids) == 0 {
		return map[int64]Food{}, nil
	}

	catalogue, err := c.catalogue(ctx)
	if err != nil {
		return nil, err
	}

	var answer struct {
		Foods []foodAnswer `json:"foods"`
	}

	err = c.call(ctx, "/api/v2/get_foods", firstRevision, map[string]any{"ids": ids}, &answer)
	if err != nil {
		return nil, err
	}

	foods := make(map[int64]Food, len(answer.Foods))
	for _, given := range answer.Foods {
		foods[given.ID] = given.food(catalogue)
	}

	return foods, nil
}

// food is a food as the package gives it, its nutrients named from the
// catalogue. A nutrient the catalogue does not have keeps its id alone.
func (f *foodAnswer) food(catalogue map[int64]Nutrient) Food {
	food := Food{ID: f.ID, Name: f.Name, Source: f.Source, DefaultMeasureID: f.DefaultMeasureID}

	for _, given := range f.Measures {
		measure := Measure{ID: given.ID, Name: given.Name, Quantity: 1, Servings: given.Type == recipeMeasure}

		if given.Amount != nil {
			measure.Quantity = *given.Amount
		}

		if !measure.Servings {
			measure.Grams = given.Value
		}

		food.Measures = append(food.Measures, measure)
	}

	if len(f.Translations) != 0 {
		food.translation = f.Translations[0].TranslationID
	}

	for _, given := range f.Ingredients {
		food.Ingredients = append(food.Ingredients, Ingredient(given))
	}

	for _, given := range f.Nutrients {
		named, ok := catalogue[given.ID]
		if !ok {
			named = Nutrient{ID: given.ID}
		}

		food.Nutrients = append(food.Nutrients, Content{Nutrient: named, Amount: given.Amount})
	}

	return food
}

// measure is the measure of that id among the food's.
func (f *Food) measure(id int64) (Measure, bool) {
	for _, measure := range f.Measures {
		if measure.ID == id {
			return measure, true
		}
	}

	return Measure{}, false
}

// catalogue is the account's nutrients by id, read once for the Client.
func (c *Client) catalogue(ctx context.Context) (map[int64]Nutrient, error) {
	held := c.held()

	held.mu.Lock()
	known := held.nutrients
	held.mu.Unlock()

	if known != nil {
		return known, nil
	}

	var answer struct {
		Nutrients []nutrientAnswer `json:"nutrients"`
	}

	// The route takes a day, and the application sends the current one.
	// What is read of the answer is the catalogue, not that day's amounts,
	// so the day is not cut by the account's zone, which it may not have.
	err := c.call(ctx, "/api/v2/get_nutrients", firstRevision, map[string]any{
		"day": dayOf(time.Now().UTC()).wire(),
	}, &answer)
	if err != nil {
		return nil, err
	}

	known = make(map[int64]Nutrient, len(answer.Nutrients))
	for _, given := range answer.Nutrients {
		known[given.ID] = Nutrient(given)
	}

	held.mu.Lock()
	held.nutrients = known
	held.mu.Unlock()

	return known, nil
}
