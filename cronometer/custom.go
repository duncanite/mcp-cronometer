package cronometer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The nutrients a custom food always has, by their ids in every account's
// catalogue; Nutrients has the rest.
const (
	NutrientEnergy       = 208
	NutrientProtein      = 203
	NutrientFat          = 204
	NutrientCarbs        = 205
	NutrientFiber        = 291
	NutrientSugar        = 269
	NutrientSodium       = 307
	NutrientSaturatedFat = 606
)

// The nutrients Cronometer keeps beside those a food is given, and that
// follow from them: protein, fat and carbohydrates a second time, alcohol,
// and the carbohydrates that are no fiber.
const (
	mirrorProtein = -203
	mirrorFat     = -204
	mirrorCarbs   = -205
	mirrorAlcohol = -221
	netCarbs      = -1205
)

const (
	// sourceCustom is the source of a food the account made.
	sourceCustom = "Custom"
	// gramsPerOunce is what the application gives the ounce every food it
	// makes can be counted in.
	gramsPerOunce = 28.3495231
	// measureWeight and measureNamed are the types of a measure that is a
	// weight, and of one that is so many of something.
	measureWeight = "Weight"
	measureNamed  = "Atomic"
)

// led is a serving's name that starts with how many it is: "2 cookies".
var led = regexp.MustCompile(`^\s*(\d+(?:\.\d+)?)\s+(\S.*)$`)

// CustomFood is a food to make in the account.
type CustomFood struct {
	Name string
	// Serving names the food's own measure, a slice, a bar, and Grams is
	// what one weighs.
	Serving string
	Grams   float64
	// Nutrients is what one serving holds, by the nutrient's id, each in
	// the nutrient's unit. One left out of those a food always has is
	// none of it.
	Nutrients map[int64]float64
	// Barcodes is the product's codes, as printed.
	Barcodes []string
}

// FoodChange is what to change of a custom food. A nil field is kept as it
// is.
type FoodChange struct {
	Name *string
	// Serving renames the food's own measure. A name that starts with how
	// many it is, "2 cookies", is that many of the rest.
	Serving *string
	// Grams is what the measure weighs. Changing it alone keeps what 100
	// grams of the food hold, so what a serving holds follows the weight.
	Grams *float64
	// Quantity is how many of its name the measure is. Changing it alone
	// keeps the measure's weight.
	Quantity *float64
	// Nutrients is what one serving holds of the nutrients to change, by
	// the nutrient's id: one serving at the weight the change leaves.
	Nutrients map[int64]float64
	// Barcodes replaces the food's codes; an empty list leaves it none.
	Barcodes *[]string
}

// Nutrients is the account's catalogue of nutrients, by id.
func (c *Client) Nutrients(ctx context.Context) ([]Nutrient, error) {
	catalogue, err := c.catalogue(ctx)
	if err != nil {
		return nil, err
	}

	nutrients := make([]Nutrient, 0, len(catalogue))
	for _, nutrient := range catalogue {
		nutrients = append(nutrients, nutrient)
	}

	slices.SortFunc(nutrients, func(one, other Nutrient) int { return int(one.ID - other.ID) })

	return nutrients, nil
}

// AddFood makes a food in the account and returns its id. Cronometer keeps
// what 100 grams of a food hold, to the hundredth: that is worked out here
// from what one serving holds.
func (c *Client) AddFood(ctx context.Context, food CustomFood) (int64, error) {
	switch {
	case strings.TrimSpace(food.Name) == "":
		return 0, fmt.Errorf("%w: a food with no name", ErrArgument)
	case strings.TrimSpace(food.Serving) == "":
		return 0, fmt.Errorf("%w: a serving with no name", ErrArgument)
	case !positive(food.Grams):
		return 0, fmt.Errorf("%w: a serving of %v grams", ErrArgument, food.Grams)
	}

	if err := given(food.Nutrients); err != nil {
		return 0, err
	}

	codes, err := barcodes(food.Barcodes)
	if err != nil {
		return 0, err
	}

	held := map[int64]float64{
		NutrientEnergy: 0, NutrientProtein: 0, NutrientFat: 0, NutrientCarbs: 0,
		NutrientFiber: 0, NutrientSugar: 0, NutrientSodium: 0, NutrientSaturatedFat: 0,
	}
	for id, amount := range food.Nutrients {
		held[id] = hundredths(amount * percent / food.Grams)
	}

	held[mirrorProtein], held[mirrorFat], held[mirrorCarbs] = held[NutrientProtein], held[NutrientFat], held[NutrientCarbs]
	held[mirrorAlcohol] = 0
	held[netCarbs] = hundredths(max(0, held[NutrientCarbs]-held[NutrientFiber]))

	ids := make([]int64, 0, len(held))
	for id := range held {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	nutrients := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		nutrients = append(nutrients, map[string]any{"id": id, "amount": held[id]})
	}

	weight := func(name string, grams float64) map[string]any {
		return map[string]any{"id": 0, "name": name, "value": grams, "amount": 1.0, "type": measureWeight}
	}

	var answer struct {
		ID int64 `json:"id"`
	}

	err = c.call(ctx, "/api/v2/add_food", firstRevision, map[string]any{
		"data": map[string]any{
			"id":               0,
			"name":             food.Name,
			"category":         0,
			"owner":            nil,
			"retired":          nil,
			"source":           nil,
			"defaultMeasureId": 0,
			"comments":         nil,
			"alternateId":      nil,
			// The first measure is the one Cronometer proposes.
			"measures": []map[string]any{
				weight(food.Serving, food.Grams),
				weight("g", 1),
				weight("oz", gramsPerOunce),
			},
			"labelType":  "AMERICAN_2016",
			"nutrients":  nutrients,
			"properties": map[string]any{},
			"foodTags":   []any{},
			"barcodes":   codes,
		},
	}, &answer)
	if err != nil {
		return 0, err
	}

	if answer.ID == 0 {
		return 0, fmt.Errorf("%w: no id for the food added", ErrAnswer)
	}

	return answer.ID, nil
}

// given is whether nutrients can be a food's: none of those that follow
// from others, and none below nothing.
func given(nutrients map[int64]float64) error {
	for id, amount := range nutrients {
		switch {
		case id == mirrorProtein || id == mirrorFat || id == mirrorCarbs || id == mirrorAlcohol || id == netCarbs:
			return fmt.Errorf("%w: nutrient %d follows from others and is not given", ErrArgument, id)
		case !countable(amount):
			return fmt.Errorf("%w: %v of nutrient %d", ErrArgument, amount, id)
		}
	}

	return nil
}

// hundredths is an amount to the hundredth, the precision the application
// keeps a custom food's nutrients to.
func hundredths(amount float64) float64 {
	const hundred = 100

	return math.Round(amount*hundred) / hundred
}

// ChangeFood changes a food the account made. The food is read whole and
// sent back whole with what changed, as the application does; a food that
// is not the account's own, or that is a recipe, is ErrArgument.
func (c *Client) ChangeFood(ctx context.Context, foodID int64, change FoodChange) error {
	if err := change.valid(); err != nil {
		return err
	}

	done, err := c.edit(ctx)
	if err != nil {
		return err
	}

	defer done()

	food, err := c.custom(ctx, foodID)
	if err != nil {
		return err
	}

	if err = change.apply(food); err != nil {
		return fmt.Errorf("food %d: %w", foodID, err)
	}

	return c.save(ctx, foodID, food)
}

// RetireFood retires a food the account made: it leaves the searches and
// the account's list of foods, and stays in the diary entries that have it.
func (c *Client) RetireFood(ctx context.Context, foodID int64) error {
	done, err := c.edit(ctx)
	if err != nil {
		return err
	}

	defer done()

	food, err := c.custom(ctx, foodID)
	if err != nil {
		return err
	}

	food["retired"] = true

	return c.save(ctx, foodID, food)
}

// valid is whether the change can be made of some food.
func (f FoodChange) valid() error {
	switch {
	case f.Name == nil && f.Serving == nil && f.Grams == nil && f.Quantity == nil && len(f.Nutrients) == 0 &&
		f.Barcodes == nil:
		return fmt.Errorf("%w: nothing to change", ErrArgument)
	case f.Name != nil && strings.TrimSpace(*f.Name) == "":
		return fmt.Errorf("%w: a food with no name", ErrArgument)
	case f.Serving != nil && strings.TrimSpace(*f.Serving) == "":
		return fmt.Errorf("%w: a serving with no name", ErrArgument)
	case f.Grams != nil && !positive(*f.Grams):
		return fmt.Errorf("%w: a serving of %v grams", ErrArgument, *f.Grams)
	case f.Quantity != nil && !positive(*f.Quantity):
		return fmt.Errorf("%w: a serving of %v of something", ErrArgument, *f.Quantity)
	}

	return given(f.Nutrients)
}

// apply makes the change in a food as Cronometer gave it.
func (f FoodChange) apply(food map[string]any) error {
	if f.Barcodes != nil {
		codes, err := barcodes(*f.Barcodes)
		if err != nil {
			return err
		}

		food["barcodes"] = codes
	}

	if f.Name != nil {
		// A food is named once more for each language it has a name in.
		for _, translation := range objects(food["translations"]) {
			if translation["name"] == food["name"] {
				translation["name"] = *f.Name
			}
		}

		food["name"] = *f.Name
	}

	f.hold(food, f.measure(food))

	return nil
}

// hold makes the change in what the food holds, from what one serving of
// that weight does.
func (f FoodChange) hold(food map[string]any, grams float64) {
	if len(f.Nutrients) == 0 {
		return
	}

	held := contents{list: objects(food["nutrients"])}

	for nutrient, serving := range f.Nutrients {
		held.set(nutrient, hundredths(serving*percent/grams))
	}

	// What follows from the nutrients given follows them.
	for from, mirror := range map[int64]int64{
		NutrientProtein: mirrorProtein, NutrientFat: mirrorFat, NutrientCarbs: mirrorCarbs,
	} {
		if _, changed := f.Nutrients[from]; changed {
			held.set(mirror, held.amount(from))
		}
	}

	_, carbs := f.Nutrients[NutrientCarbs]
	_, fiber := f.Nutrients[NutrientFiber]

	if carbs || fiber {
		held.set(netCarbs, hundredths(max(0, held.amount(NutrientCarbs)-held.amount(NutrientFiber))))
	}

	whole := make([]any, 0, len(held.list))
	for _, nutrient := range held.list {
		whole = append(whole, nutrient)
	}

	food["nutrients"] = whole
}

// contents is what a food holds, as Cronometer gave it: each nutrient with
// whatever else Cronometer says of it, which a change keeps.
type contents struct {
	list []map[string]any
}

// set is the amount of a nutrient, which the food gains when it has none
// of it.
func (c *contents) set(nutrient int64, amount float64) {
	for _, held := range c.list {
		if number(held["id"]) == float64(nutrient) {
			held["amount"] = amount

			return
		}
	}

	c.list = append(c.list, map[string]any{"id": nutrient, "amount": amount})
}

// amount is how much of a nutrient the food holds; nothing of one it does
// not have.
func (c *contents) amount(nutrient int64) float64 {
	for _, held := range c.list {
		if number(held["id"]) == float64(nutrient) {
			return number(held["amount"])
		}
	}

	return 0
}

// measure makes the change in the food's own measure, the one Cronometer
// proposes, and returns what the measure then weighs: 100 grams, for a food
// that has no measure.
func (f FoodChange) measure(food map[string]any) float64 {
	measures := objects(food["measures"])
	if len(measures) == 0 {
		return percent
	}

	own := measures[0]

	for _, measure := range measures {
		if measure["id"] != nil && measure["id"] == food["defaultMeasureId"] {
			own = measure
		}
	}

	quantity := f.Quantity

	if f.Serving != nil {
		name, many := counted(*f.Serving)
		own["name"] = name

		if quantity == nil {
			quantity = many
		}
	}

	if f.Grams != nil {
		own["value"] = *f.Grams
	}

	// A measure whose weight or quantity is set is so many of its name: the
	// application shows a measure of another type, 400 of a food first
	// kept as "400 g", as that many of the new name, with no weight.
	if f.Grams != nil || quantity != nil {
		own["amount"] = 1.0
		if quantity != nil {
			own["amount"] = *quantity
		}

		own["type"] = measureNamed
	}

	if grams := number(own["value"]); grams > 0 {
		return grams
	}

	return percent
}

// counted is a serving's name without how many it is, and how many when
// the name starts with it: Cronometer takes that off the front of a new
// measure's name, and leaves the name of a measure it has as it is sent.
func counted(name string) (string, *float64) {
	parts := led.FindStringSubmatch(name)
	if parts == nil {
		return name, nil
	}

	many, err := strconv.ParseFloat(parts[1], 64)
	if err != nil || many <= 0 {
		return name, nil
	}

	return parts[2], &many
}

// custom is a food the account made, whole, as Cronometer gives it. A food
// that is not the account's own, or that is made of other foods, is
// ErrArgument.
func (c *Client) custom(ctx context.Context, foodID int64) (map[string]any, error) {
	food, err := c.whole(ctx, foodID)
	if err != nil {
		return nil, err
	}

	switch {
	case food["source"] != sourceCustom:
		return nil, fmt.Errorf("%w: food %d is not one the account made", ErrArgument, foodID)
	case len(objects(food["ingredients"])) != 0:
		return nil, fmt.Errorf("%w: food %d is a recipe", ErrArgument, foodID)
	}

	return food, nil
}

// whole is a food as Cronometer gives it, every field of it, its numbers
// as they are written.
func (c *Client) whole(ctx context.Context, foodID int64) (map[string]any, error) {
	var raw json.RawMessage

	err := c.call(ctx, "/api/v2/get_food", firstRevision, map[string]any{"id": foodID}, &raw)
	if err != nil {
		return nil, err
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var food map[string]any

	if err = decoder.Decode(&food); err != nil || food == nil {
		return nil, fmt.Errorf("%w: food %d is no object", ErrAnswer, foodID)
	}

	if number(food["id"]) != float64(foodID) {
		return nil, fmt.Errorf("%w: no food %d", ErrArgument, foodID)
	}

	return food, nil
}

// save sends a food back whole, which changes the food of that id.
func (c *Client) save(ctx context.Context, foodID int64, food map[string]any) error {
	// What Cronometer says of a food beside the food is not the food's.
	delete(food, "messages")

	var answer struct {
		ID int64 `json:"id"`
	}

	err := c.call(ctx, "/api/v2/add_food", firstRevision, map[string]any{"data": food}, &answer)
	if err != nil {
		return err
	}

	if answer.ID != foodID {
		return fmt.Errorf("%w: the change of food %d answered %d", ErrAnswer, foodID, answer.ID)
	}

	return nil
}

// objects is the objects of a list of an answer; none for anything else.
func objects(list any) []map[string]any {
	items, isList := list.([]any)
	if !isList {
		return nil
	}

	found := make([]map[string]any, 0, len(items))

	for _, item := range items {
		if object, isObject := item.(map[string]any); isObject {
			found = append(found, object)
		}
	}

	return found
}

// number is a number of an answer, or of what this client put in one;
// zero for anything else.
func number(value any) float64 {
	switch held := value.(type) {
	case json.Number:
		parsed, _ := held.Float64()

		return parsed
	case float64:
		return held
	case int64:
		return float64(held)
	}

	return 0
}
