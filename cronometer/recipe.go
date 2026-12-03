package cronometer

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	// wholeRecipe is the name of the measure a recipe is counted whole by.
	wholeRecipe = "full recipe"
	// gram is the name of the measure a food is counted in grams by.
	gram = "g"
	// forgetRevision is the revision of the route that forgets foods.
	forgetRevision = 2
	// millionth is the precision the application keeps a recipe's
	// nutrients to.
	millionth = 1e6
)

// Ingredient is so many grams of a food, in a recipe.
type Ingredient struct {
	FoodID int64
	Grams  float64
	// MeasureID is the measure the application shows the amount in, which
	// changes nothing of what the recipe holds. Zero is the food's gram, or
	// the measure it proposes when it has no gram.
	MeasureID int64
}

// Recipe is a recipe to make in the account: a food made of others, which
// holds what they hold.
type Recipe struct {
	Name        string
	Ingredients []Ingredient
	// Serving names the recipe's own measure, and Grams is what one
	// weighs; zero is the whole recipe.
	Serving string
	Grams   float64
	Notes   string
}

// RecipeChange is what to change of a recipe. A nil field is kept as it
// is.
type RecipeChange struct {
	Name *string
	// Ingredients, when it is not empty, takes the place of every
	// ingredient the recipe has.
	Ingredients []Ingredient
	// Grams is what the recipe's own measure weighs.
	Grams *float64
	Notes *string
}

// AddRecipe makes a recipe in the account and returns its id. What 100
// grams of it hold is worked out here from its ingredients, as the
// application does: Cronometer keeps what it is sent.
func (c *Client) AddRecipe(ctx context.Context, recipe Recipe) (int64, error) {
	switch {
	case strings.TrimSpace(recipe.Name) == "":
		return 0, fmt.Errorf("%w: a recipe with no name", ErrArgument)
	case strings.TrimSpace(recipe.Serving) == "":
		return 0, fmt.Errorf("%w: a serving with no name", ErrArgument)
	case recipe.Grams != 0 && !positive(recipe.Grams):
		return 0, fmt.Errorf("%w: a serving of %v grams", ErrArgument, recipe.Grams)
	}

	made, err := c.mix(ctx, recipe.Ingredients)
	if err != nil {
		return 0, err
	}

	serving := recipe.Grams
	if serving == 0 {
		serving = made.grams
	}

	weight := func(name string, grams float64) map[string]any {
		return map[string]any{"id": 0, "name": name, "value": grams, "amount": 1.0, "type": measureWeight}
	}

	var notes any
	if recipe.Notes != "" {
		notes = recipe.Notes
	}

	var answer struct {
		ID int64 `json:"id"`
	}

	err = c.call(ctx, "/api/v2/add_food", firstRevision, map[string]any{
		"data": map[string]any{
			"id":               0,
			"name":             recipe.Name,
			"category":         0,
			"owner":            nil,
			"retired":          nil,
			"source":           nil,
			"defaultMeasureId": 0,
			"comments":         notes,
			"alternateId":      nil,
			// What makes a food a recipe.
			"ingredients": made.rows,
			// The first measure is the one Cronometer proposes.
			"measures": []map[string]any{
				weight(recipe.Serving, serving), weight(gram, 1), weight("oz", gramsPerOunce),
				weight(wholeRecipe, made.grams),
			},
			"labelType":  "AMERICAN_2016",
			"nutrients":  made.nutrients,
			"properties": map[string]any{"advancedServingSize": "false"},
			"foodTags":   []any{},
		},
	}, &answer)
	if err != nil {
		return 0, err
	}

	if answer.ID == 0 {
		return 0, fmt.Errorf("%w: no id for the recipe added", ErrAnswer)
	}

	return answer.ID, nil
}

// mixed is ingredients as a recipe keeps them: the rows, what 100 grams of
// them all hold, and what they weigh.
type mixed struct {
	rows      []any
	nutrients []any
	grams     float64
}

// mix reads the ingredients' foods and works out the recipe they make. An
// ingredient that is no food, or a food counted in servings, which has no
// weight to be an ingredient by, is ErrArgument.
func (c *Client) mix(ctx context.Context, ingredients []Ingredient) (mixed, error) {
	if len(ingredients) == 0 {
		return mixed{}, fmt.Errorf("%w: a recipe of no ingredient", ErrArgument)
	}

	ids := make([]int64, 0, len(ingredients))

	for _, ingredient := range ingredients {
		if !positive(ingredient.Grams) {
			return mixed{}, fmt.Errorf("%w: %v grams of food %d", ErrArgument, ingredient.Grams, ingredient.FoodID)
		}

		ids = append(ids, ingredient.FoodID)
	}

	foods, err := c.foods(ctx, slices.Compact(slices.Sorted(slices.Values(ids))))
	if err != nil {
		return mixed{}, err
	}

	var made mixed

	held := map[int64]float64{}

	for _, ingredient := range ingredients {
		food, known := foods[ingredient.FoodID]
		if !known {
			return mixed{}, fmt.Errorf("%w: no food %d", ErrArgument, ingredient.FoodID)
		}

		proposed, _ := food.measure(food.DefaultMeasureID)
		if proposed.Servings {
			return mixed{}, fmt.Errorf("%w: food %d is counted in servings, and has no weight to be an ingredient by",
				ErrArgument, ingredient.FoodID)
		}

		made.rows = append(made.rows, map[string]any{
			"id": 0, "foodId": ingredient.FoodID, "measureId": ingredient.shown(food),
			"translationId": food.translation, "grams": ingredient.Grams, "value": ingredient.Grams,
		})
		made.grams += ingredient.Grams

		for _, content := range food.Nutrients {
			held[content.ID] += content.Amount * ingredient.Grams / percent
		}
	}

	nutrients := make([]int64, 0, len(held))
	for nutrient := range held {
		nutrients = append(nutrients, nutrient)
	}

	slices.Sort(nutrients)

	for _, nutrient := range nutrients {
		made.nutrients = append(made.nutrients, map[string]any{
			"id": nutrient, "amount": math.Round(held[nutrient]*percent/made.grams*millionth) / millionth,
		})
	}

	return made, nil
}

// shown is the measure the application shows the ingredient's amount in:
// the one given, or the food's gram, or the one the food proposes when it
// has no gram.
func (i Ingredient) shown(food Food) int64 {
	if i.MeasureID != 0 {
		return i.MeasureID
	}

	for _, measure := range food.Measures {
		if measure.Name == gram && measure.Grams == 1 {
			return measure.ID
		}
	}

	return food.DefaultMeasureID
}

// ChangeRecipe changes a recipe the account made, as ChangeFood changes a
// food: read whole, sent back whole. New ingredients are worked out as
// AddRecipe does, the measure the recipe is counted whole by follows what
// they weigh, and so does its own measure when it was the whole recipe. A
// saved meal is not changed, nor the ingredients or the serving of a recipe
// counted in servings.
func (c *Client) ChangeRecipe(ctx context.Context, foodID int64, change RecipeChange) error {
	switch {
	case change.Name == nil && len(change.Ingredients) == 0 && change.Grams == nil && change.Notes == nil:
		return fmt.Errorf("%w: nothing to change", ErrArgument)
	case change.Name != nil && strings.TrimSpace(*change.Name) == "":
		return fmt.Errorf("%w: a recipe with no name", ErrArgument)
	case change.Grams != nil && !positive(*change.Grams):
		return fmt.Errorf("%w: a serving of %v grams", ErrArgument, *change.Grams)
	case slices.ContainsFunc(change.Ingredients, func(one Ingredient) bool { return one.FoodID == foodID }):
		return fmt.Errorf("%w: recipe %d as an ingredient of itself", ErrArgument, foodID)
	}

	done, err := c.edit(ctx)
	if err != nil {
		return err
	}

	defer done()

	recipe, err := c.recipe(ctx, foodID)
	if err != nil {
		return err
	}

	if recipe["meal"] == true {
		return fmt.Errorf("%w: food %d is a saved meal", ErrArgument, foodID)
	}

	if err = c.remix(ctx, recipe, change); err != nil {
		return fmt.Errorf("recipe %d: %w", foodID, err)
	}

	if change.Name != nil {
		for _, translation := range objects(recipe["translations"]) {
			if translation["name"] == recipe["name"] {
				translation["name"] = *change.Name
			}
		}

		recipe["name"] = *change.Name
	}

	if change.Notes != nil {
		recipe["comments"] = *change.Notes
	}

	return c.save(ctx, foodID, recipe)
}

// remix makes a change of ingredients and of serving in a recipe as
// Cronometer gave it.
func (c *Client) remix(ctx context.Context, recipe map[string]any, change RecipeChange) error {
	if len(change.Ingredients) == 0 && change.Grams == nil {
		return nil
	}

	whole, own, err := weighed(recipe)
	if err != nil {
		return err
	}

	// Compared as measures, not as weights: two may weigh the same.
	ownIsWhole := own != nil && whole != nil && own["id"] == whole["id"]

	if len(change.Ingredients) != 0 {
		made, mixErr := c.mix(ctx, change.Ingredients)
		if mixErr != nil {
			return mixErr
		}

		recipe["ingredients"], recipe["nutrients"] = made.rows, made.nutrients

		// A serving that was the whole recipe stays the whole recipe.
		if own != nil && whole != nil && !ownIsWhole && number(own["value"]) == number(whole["value"]) {
			own["value"] = made.grams
		}

		if whole != nil {
			whole["value"] = made.grams
		}
	}

	switch {
	case change.Grams == nil:
		return nil
	case own == nil:
		return fmt.Errorf("%w: it has no serving of its own to weigh", ErrArgument)
	case ownIsWhole && *change.Grams != number(own["value"]):
		return fmt.Errorf("%w: its serving is the whole recipe, which weighs what its ingredients do", ErrArgument)
	}

	own["value"] = *change.Grams

	return nil
}

// weighed is the measure a recipe is counted whole by, and its own, the
// one Cronometer proposes; nil for one it does not have. A recipe counted
// in servings has no weight to change: ErrArgument.
func weighed(recipe map[string]any) (whole, own map[string]any, err error) {
	for _, measure := range objects(recipe["measures"]) {
		if measure["type"] == recipeMeasure {
			return nil, nil, fmt.Errorf(
				"%w: it is counted in servings, and its ingredients and its serving are not changed here", ErrArgument,
			)
		}

		if measure["name"] == wholeRecipe {
			whole = measure
		}

		if measure["id"] != nil && measure["id"] == recipe["defaultMeasureId"] {
			own = measure
		}
	}

	return whole, own, nil
}

// recipe is a recipe or a saved meal the account made, whole. Any other
// food is ErrArgument.
func (c *Client) recipe(ctx context.Context, foodID int64) (map[string]any, error) {
	food, err := c.whole(ctx, foodID)
	if err != nil {
		return nil, err
	}

	if food["source"] != sourceCustom || len(objects(food["ingredients"])) == 0 {
		return nil, fmt.Errorf("%w: food %d is no recipe the account made", ErrArgument, foodID)
	}

	return food, nil
}

// RemoveRecipe removes a recipe or a saved meal the account made. It is
// retired, as RetireFood retires a food, unless forever: then Cronometer
// deletes it, and with it every diary entry that has it.
func (c *Client) RemoveRecipe(ctx context.Context, foodID int64, forever bool) error {
	done, err := c.edit(ctx)
	if err != nil {
		return err
	}

	defer done()

	if _, err = c.recipe(ctx, foodID); err != nil {
		return err
	}

	removal := map[string]any{"id": foodID}
	if !forever {
		removal["retire"] = true
	}

	var said verdict

	if err = c.call(ctx, "/api/v2/del_food", firstRevision, removal, &said); err != nil {
		return err
	}

	// The route has nothing to answer but that it did.
	if said.Result != resultDone {
		return fmt.Errorf("%w: the removal of recipe %d was answered %q", ErrAnswer, foodID, said.Result)
	}

	return nil
}

// Forget takes foods out of those Cronometer remembers the account logging,
// as the application does of a recipe it deleted.
func (c *Client) Forget(ctx context.Context, foodIDs ...int64) error {
	if len(foodIDs) == 0 {
		return fmt.Errorf("%w: no food to forget", ErrArgument)
	}

	return c.call(ctx, "/api/v2/delete_recent_foods", forgetRevision, map[string]any{"servingFoodIds": foodIDs}, nil)
}
