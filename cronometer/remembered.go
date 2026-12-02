package cronometer

import (
	"context"
	"slices"
)

// Remembered is a food the account logged, as Cronometer remembers it: the
// food, and the serving of it the account last chose.
type Remembered struct {
	FoodID int64
	Name   string
	Source string
	// Count ranks how often the food is logged. It orders the foods and is
	// no number of diary entries.
	Count int64
	// MeasureID and Measure are the measure of the serving remembered;
	// Measure is empty when the food no longer has it.
	MeasureID int64
	Measure   string
	// Amount is the serving remembered: grams, or servings when Servings.
	Amount   float64
	Servings bool
}

// servingAnswer is the serving Cronometer remembers of a food, on the wire.
type servingAnswer struct {
	MeasureID int64   `json:"measureId"`
	Grams     float64 `json:"grams"`
}

// rememberedAnswer is a food the account logged, on the wire.
type rememberedAnswer struct {
	Count   int64         `json:"count"`
	Food    foodAnswer    `json:"food"`
	Serving servingAnswer `json:"serving"`
}

// Recent is the foods the account logged lately, the latest first, as the
// application lists them: a list Cronometer keeps, of some fifty foods at
// most, that outlives the diary entries it was made from.
func (c *Client) Recent(ctx context.Context) ([]Remembered, error) {
	var answer struct {
		Servings []rememberedAnswer `json:"servings"`
	}

	err := c.call(ctx, "/api/v2/get_recent_foods", firstRevision, nil, &answer)
	if err != nil {
		return nil, err
	}

	foods := make([]Remembered, 0, len(answer.Servings))

	for _, given := range answer.Servings {
		food := given.Food.food(nil)
		remembered := Remembered{
			FoodID: food.ID, Name: food.Name, Source: food.Source, Count: given.Count,
			MeasureID: given.Serving.MeasureID, Amount: given.Serving.Grams,
		}

		// As for a diary entry: a serving whose measure the food no longer
		// has is read by the food's default one.
		measure, has := food.measure(given.Serving.MeasureID)
		if has {
			remembered.Measure = measure.Name
		} else {
			measure, _ = food.measure(food.DefaultMeasureID)
		}

		remembered.Servings = measure.Servings

		foods = append(foods, remembered)
	}

	// The route answers the oldest first.
	slices.Reverse(foods)

	return foods, nil
}
