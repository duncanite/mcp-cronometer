package cronometer

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	// The pace Cronometer is asked at whether it has read a list of
	// ingredients: soon, then less and less often.
	firstWait = 250 * time.Millisecond
	longWait  = time.Second
	// done is the progress of a job that has nothing more to do.
	done = 100
)

// Match is a line of a list of ingredients as Cronometer read it.
type Match struct {
	// Line is the line as it was written, and Read what Cronometer took
	// from it for the food's name.
	Line string
	Read string
	// FoodID is the food it matched the line to, zero when none, MeasureID
	// the measure it read the amount in, and Grams what the amount weighs.
	FoodID    int64
	MeasureID int64
	Grams     float64
	// Sized is whether the amount the line gives is one of the food's
	// measures; when it is not, the weight is Cronometer's guess.
	Sized bool
	// Others is the foods it considered, the best first.
	Others []int64
}

// Ingredient is the line as an ingredient of a recipe.
func (m Match) Ingredient() Ingredient {
	return Ingredient{FoodID: m.FoodID, Grams: m.Grams, MeasureID: m.MeasureID}
}

// Imported is a list of ingredients as Cronometer read it.
type Imported struct {
	// Name is the name Cronometer proposes for the recipe; it may be empty.
	Name string
	// Matched is the lines read as a weight of a food, of which a recipe
	// can be made, and Unmatched the others.
	Matched   []Match
	Unmatched []Match
}

// lineAnswer is a line of ingredients as read, on the wire.
type lineAnswer struct {
	Line       string           `json:"rawIngredientImport"`
	Read       string           `json:"description"`
	Ingredient ingredientAnswer `json:"ingredient"`
	Sized      bool             `json:"servingSizeMatchFound"`
	Others     []int64          `json:"topKFoodIds"`
}

// namedAnswer is the recipe a list of ingredients was read as, on the wire.
type namedAnswer struct {
	Name string `json:"name"`
}

// readAnswer is what a list of ingredients was read as, on the wire.
type readAnswer struct {
	Entries []lineAnswer `json:"entries"`
	Recipe  namedAnswer  `json:"recipe"`
}

// jobAnswer is the state of a job Cronometer does in its own time.
type jobAnswer struct {
	ID       string      `json:"id"`
	Failed   bool        `json:"isError"`
	Progress float64     `json:"progress"`
	Message  string      `json:"message"`
	Result   *readAnswer `json:"result"`
}

// ImportRecipe has Cronometer read a list of ingredients written as one
// would write them, a line each ("2 tbsp olive oil"), and match each to a
// food and a weight. Its matches are guesses, to be read before a recipe is
// made of them. Cronometer reads in its own time: it is asked for what it
// read until it has it, or until ctx is done.
func (c *Client) ImportRecipe(ctx context.Context, ingredients string) (Imported, error) {
	if strings.TrimSpace(ingredients) == "" {
		return Imported{}, fmt.Errorf("%w: no ingredient to read", ErrArgument)
	}

	var job jobAnswer

	err := c.call(ctx, "/api/v2/import_recipe", firstRevision, map[string]any{
		// The route reads a page's recipe or a text's: no page.
		"url":          "",
		"ingredients":  ingredients,
		"enable_async": true,
	}, &job)
	if err != nil {
		return Imported{}, err
	}

	read, err := c.await(ctx, job)
	if err != nil {
		return Imported{}, err
	}

	imported := Imported{Name: read.Recipe.Name}

	for _, line := range read.Entries {
		match := Match{
			Line: line.Line, Read: line.Read, FoodID: line.Ingredient.FoodID, MeasureID: line.Ingredient.MeasureID,
			Grams: line.Ingredient.Grams, Sized: line.Sized, Others: line.Others,
		}

		// A line with no food, or with no weight, makes no ingredient.
		if match.FoodID != 0 && positive(match.Grams) {
			imported.Matched = append(imported.Matched, match)
		} else {
			imported.Unmatched = append(imported.Unmatched, match)
		}
	}

	return imported, nil
}

// await asks Cronometer for what a job read until it has it: soon after the
// job's first answer, then less and less often. A short list may be read by
// that first answer.
func (c *Client) await(ctx context.Context, job jobAnswer) (*readAnswer, error) {
	started := job.ID

	for wait := firstWait; ; wait = min(2*wait, longWait) {
		switch {
		case job.Failed:
			return nil, fmt.Errorf("%w: the import: %s", ErrRefused, job.Message)
		case job.Result != nil:
			return job.Result, nil
		case job.Progress >= done:
			return nil, fmt.Errorf("%w: the import ended with nothing read", ErrAnswer)
		case started == "":
			return nil, fmt.Errorf("%w: the import was given no id", ErrAnswer)
		}

		timer := time.NewTimer(wait)

		select {
		case <-ctx.Done():
			timer.Stop()

			return nil, fmt.Errorf("the import was not read when it was given up: %w", ctx.Err())
		case <-timer.C:
		}

		job = jobAnswer{}

		err := c.call(ctx, "/api/v2/poll_async_result", firstRevision, map[string]any{
			"futureId":   started,
			"resultType": "recipe",
		}, &job)
		if err != nil {
			return nil, err
		}
	}
}
