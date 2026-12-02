package cronometer

import (
	"context"
	"encoding/json"
	"fmt"
)

// allTargets is the score that holds every nutrient the account tracks.
const allTargets = "All Targets"

// Nutrition is what an account consumed on a day, of every nutrient it
// tracks in Cronometer. A nutrient the account does not track is not there.
type Nutrition struct {
	Day       Day
	Nutrients []Content
}

// componentAnswer is what a score counts of one nutrient, on the wire.
type componentAnswer struct {
	NutrientID int64   `json:"nutrientId"`
	Amount     float64 `json:"amount"`
}

// scoreAnswer is one of a day's scores on the wire.
type scoreAnswer struct {
	Title      string            `json:"title"`
	Components []componentAnswer `json:"components"`
}

// Nutrition is what the account consumed on that day. A day with no
// serving holds nothing, and Cronometer is not asked.
func (c *Client) Nutrition(ctx context.Context, day Day) (Nutrition, error) {
	diary, err := c.read(ctx, day)
	if err != nil {
		return Nutrition{}, err
	}

	servings := []json.Number{}

	for _, entry := range diary.entries {
		if entry.Type == KindServing {
			servings = append(servings, entry.ServingID)
		}
	}

	nutrition := Nutrition{Day: day, Nutrients: []Content{}}
	if len(servings) == 0 {
		return nutrition, nil
	}

	catalogue, err := c.catalogue(ctx)
	if err != nil {
		return Nutrition{}, err
	}

	var answer struct {
		Scores []scoreAnswer `json:"scores"`
	}

	// The route scores the servings it is given; the application sends
	// these two days with them, whatever the day.
	err = c.call(ctx, "/api/v2/get_nutrition_scores", firstRevision, map[string]any{
		"startDay":    "1900-1-1",
		"endDay":      "1900-1-1",
		"servingIds":  servings,
		"supplements": "true",
	}, &answer)
	if err != nil {
		return Nutrition{}, err
	}

	for _, score := range answer.Scores {
		if score.Title != allTargets {
			continue
		}

		for _, component := range score.Components {
			named, ok := catalogue[component.NutrientID]
			if !ok {
				named = Nutrient{ID: component.NutrientID}
			}

			nutrition.Nutrients = append(nutrition.Nutrients, Content{Nutrient: named, Amount: component.Amount})
		}

		return nutrition, nil
	}

	return Nutrition{}, fmt.Errorf("%w: no %q among the scores of %s", ErrAnswer, allTargets, day)
}
