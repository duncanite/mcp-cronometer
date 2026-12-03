// Package tools is the MCP tools over one Cronometer account: its diary,
// with the foods, the exercises, the notes and the biometrics of a day,
// the foods to log in it, the account's own foods and recipes among them,
// what it consumed, what it aims at, and its fasts. Add puts them on a server
// for one cronometer.Client, whatever the server is reached through.
package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/duncanite/mcp-cronometer/cronometer"
)

// Instructions is what a server that has these tools tells its client of
// them.
const Instructions = "One person's Cronometer account: their diary, with the foods, exercises, notes and " +
	"biometrics of each day, Cronometer's food database, and what they consumed of each nutrient. " +
	"To log a food: search_foods, or recent_foods and frequent_foods for what they usually eat, " +
	"then food for its measures, then add_entry. " +
	"A food Cronometer does not have is made as the account's own: add_custom_food from what its label says, " +
	"add_recipe from foods and their weights, import_recipe from ingredients as one would write them. " +
	"To log an exercise: search_activities, then add_exercise with the energy it burned. " +
	"To record a biometric such as a weight: biometric_metrics for the metric and its units, then add_biometric. " +
	"A diary group is named as diary lists the account's. " +
	"targets is what they aim at; set_macro_targets and set_macro_split change it, and are not called " +
	"before the person has seen what they have and said what they want. " +
	"Dates are YYYY-MM-DD in the account's time zone; a tool given none answers for today " +
	"and says which day that is."

const (
	unitGrams    = "g"
	unitServings = "servings"
	// hundredth is the precision amounts are given to: a day's vitamins
	// are counted in hundredths of a milligram.
	hundredth = 100
	// listed is how many of what a search matched a tool lists.
	listed = 50
	// month is how many days back a tool reads when told no first day.
	month = 30
	// patience is how long a list of ingredients is given to be read.
	patience = time.Minute
	// ownServing is what the measure of a food of the account\'s own is
	// called when it is given no name.
	ownServing = "serving"
	// modeOther is how an account sets its targets when it is neither in
	// grams nor as ratios.
	modeOther = "other"
)

type day struct {
	Date string `json:"date,omitempty" jsonschema:"the day, YYYY-MM-DD; today in the account's time zone when left out"`
}

type group struct {
	Name string `json:"name"`
}

type entry struct {
	EntryID    string   `json:"entryId,omitempty"    jsonschema:"names the entry to remove_entries, a food entry to update_entry, a note to update_note"`
	Kind       string   `json:"kind"                 jsonschema:"Serving for a food; Exercise, Note or Biometric otherwise"`
	Name       string   `json:"name,omitempty"`
	Group      string   `json:"group"                jsonschema:"the diary group, a meal, the entry is in"`
	FoodID     int64    `json:"foodId,omitempty"`
	MeasureID  int64    `json:"measureId,omitempty"`
	Measure    string   `json:"measure,omitempty"`
	Amount     float64  `json:"amount,omitempty"`
	Unit       string   `json:"unit,omitempty"       jsonschema:"what amount counts, g or servings; the unit of a biometric's value"`
	Kcal       *float64 `json:"kcal,omitempty"`
	ProteinG   *float64 `json:"proteinG,omitempty"`
	CarbsG     *float64 `json:"carbsG,omitempty"`
	FatG       *float64 `json:"fatG,omitempty"`
	Text       string   `json:"text,omitempty"       jsonschema:"a note's text"`
	ActivityID int64    `json:"activityId,omitempty" jsonschema:"an exercise's activity"`
	Minutes    float64  `json:"minutes,omitempty"    jsonschema:"how long an exercise lasted"`
	BurnedKcal float64  `json:"burnedKcal,omitempty" jsonschema:"the energy an exercise burned"`
	MetricID   int64    `json:"metricId,omitempty"   jsonschema:"what a biometric measures"`
	UnitID     int64    `json:"unitId,omitempty"     jsonschema:"the unit of a biometric's value, by its id"`
	Value      *float64 `json:"value,omitempty"      jsonschema:"a biometric's reading"`
}

type energy struct {
	TargetKcal    float64 `json:"targetKcal"    jsonschema:"the day's target, as Cronometer computes it"`
	ConsumedKcal  float64 `json:"consumedKcal"`
	RemainingKcal float64 `json:"remainingKcal"`
}

type diary struct {
	Date    string  `json:"date"`
	Groups  []group `json:"groups"           jsonschema:"the account's diary groups, by the names add_entry takes"`
	Entries []entry `json:"entries"`
	Energy  *energy `json:"energy,omitempty"`
}

type content struct {
	Name     string  `json:"name"`
	Amount   float64 `json:"amount"`
	Unit     string  `json:"unit,omitempty"`
	Category string  `json:"category,omitempty"`
}

type nutrition struct {
	Date      string    `json:"date"`
	Nutrients []content `json:"nutrients" jsonschema:"every nutrient the account tracks in Cronometer"`
}

type query struct {
	Query string `json:"query" jsonschema:"a name, or words of it"`
}

type hit struct {
	FoodID    int64  `json:"foodId"`
	Name      string `json:"name"`
	Source    string `json:"source,omitempty"`
	MeasureID int64  `json:"measureId"`
	Measure   string `json:"measure,omitempty"`
}

type hits struct {
	Foods []hit `json:"foods"`
}

type foodID struct {
	FoodID int64 `json:"foodId"`
}

type measure struct {
	MeasureID int64   `json:"measureId"`
	Name      string  `json:"name"`
	Quantity  float64 `json:"quantity"        jsonschema:"how many of name one measure is"`
	Grams     float64 `json:"grams,omitempty" jsonschema:"what one measure weighs"`
	Servings  bool    `json:"servings"        jsonschema:"an amount under this measure counts servings, not grams"`
}

type ingredient struct {
	FoodID    int64   `json:"foodId"`
	Grams     float64 `json:"grams"`
	MeasureID int64   `json:"measureId,omitempty" jsonschema:"the measure Cronometer shows the amount in; the food's gram when left out"`
}

type food struct {
	FoodID           int64        `json:"foodId"`
	Name             string       `json:"name"`
	Source           string       `json:"source,omitempty"`
	DefaultMeasureID int64        `json:"defaultMeasureId"`
	Measures         []measure    `json:"measures"`
	Per              string       `json:"per"                   jsonschema:"what the nutrients are for: 100 g or 1 serving"`
	Nutrients        []content    `json:"nutrients"`
	Ingredients      []ingredient `json:"ingredients,omitempty" jsonschema:"what a recipe is made of"`
	Warning          string       `json:"warning,omitempty"     jsonschema:"what was asked is done, and could not be read back for this answer"`
}

type cooked struct {
	Name         string       `json:"name"`
	Ingredients  []ingredient `json:"ingredients"            jsonschema:"the foods the recipe is made of, each by its weight"`
	ServingName  string       `json:"servingName,omitempty"  jsonschema:"what one serving is called; serving when left out"`
	ServingGrams float64      `json:"servingGrams,omitempty" jsonschema:"what one serving weighs; the whole recipe when left out"`
	Notes        string       `json:"notes,omitempty"`
}

type recooked struct {
	FoodID       int64        `json:"foodId"                 jsonschema:"a recipe the account made"`
	Name         *string      `json:"name,omitempty"`
	Ingredients  []ingredient `json:"ingredients,omitempty"  jsonschema:"every ingredient of the recipe, in place of those it has"`
	ServingGrams *float64     `json:"servingGrams,omitempty" jsonschema:"what one serving weighs"`
	Notes        *string      `json:"notes,omitempty"`
}

type importing struct {
	Ingredients string `json:"ingredients"        jsonschema:"the ingredients as one would write them, a line each: 2 tbsp olive oil"`
	Name        string `json:"name,omitempty"     jsonschema:"the recipe's name; the one Cronometer proposes when left out"`
	ReadOnly    bool   `json:"readOnly,omitempty" jsonschema:"read the ingredients and make no recipe of them"`
}

type match struct {
	Line      string  `json:"line"                jsonschema:"the line as it was written"`
	Read      string  `json:"read,omitempty"      jsonschema:"what Cronometer took from it for the food's name"`
	FoodID    int64   `json:"foodId,omitempty"    jsonschema:"the food it matched the line to: a guess, to be read"`
	MeasureID int64   `json:"measureId,omitempty"`
	Grams     float64 `json:"grams,omitempty"`
	Sized     bool    `json:"sized"               jsonschema:"false when the amount is none of the food's measures, and the weight a guess"`
	Others    []int64 `json:"others,omitempty"    jsonschema:"the foods it considered, the best first"`
}

type imported struct {
	Name      string  `json:"name"`
	Matched   []match `json:"matched"          jsonschema:"the lines read as a weight of a food: the recipe's ingredients"`
	Unmatched []match `json:"unmatched"        jsonschema:"the lines left out of the recipe"`
	Recipe    *food   `json:"recipe,omitempty" jsonschema:"the recipe made, as food gives one"`
}

type discarded struct {
	FoodID  int64 `json:"foodId"            jsonschema:"a recipe or a saved meal the account made"`
	Forever bool  `json:"forever,omitempty" jsonschema:"delete it, and with it every diary entry that has it; left out, it is retired and the diary keeps it"`
}

type discarding struct {
	FoodID  int64  `json:"foodId"`
	Forever bool   `json:"forever"`
	Warning string `json:"warning,omitempty"`
}

type added struct {
	FoodID    int64   `json:"foodId"`
	MeasureID int64   `json:"measureId"      jsonschema:"one of the food's measures, the one the diary shows the amount in"`
	Amount    float64 `json:"amount"         jsonschema:"grams eaten whatever the measure; servings under a measure that counts servings"`
	Group     string  `json:"group"          jsonschema:"the name of one of the account's diary groups"`
	Date      string  `json:"date,omitempty" jsonschema:"the day, YYYY-MM-DD; today in the account's time zone when left out"`
	Time      string  `json:"time,omitempty" jsonschema:"the time eaten, HH:MM; now when left out"`
}

type logged struct {
	EntryID string `json:"entryId"`
	Date    string `json:"date"`
	Group   string `json:"group"`
}

type updated struct {
	EntryID   string   `json:"entryId"`
	Date      string   `json:"date,omitempty"      jsonschema:"the day the entry is on, YYYY-MM-DD; today when left out"`
	Amount    *float64 `json:"amount,omitempty"    jsonschema:"a new amount, in what the entry's amount counts"`
	MeasureID *int64   `json:"measureId,omitempty" jsonschema:"another of the food's measures"`
	Group     *string  `json:"group,omitempty"     jsonschema:"another diary group, by name"`
}

type noted struct {
	Text  string `json:"text"`
	Group string `json:"group"          jsonschema:"the name of one of the account's diary groups"`
	Date  string `json:"date,omitempty" jsonschema:"the day, YYYY-MM-DD; today in the account's time zone when left out"`
	Time  string `json:"time,omitempty" jsonschema:"the time of the note, HH:MM; now when left out"`
}

type renoted struct {
	EntryID string `json:"entryId"        jsonschema:"the note, by its entryId in diary"`
	Text    string `json:"text"           jsonschema:"the note's new text, in place of the old"`
	Date    string `json:"date,omitempty" jsonschema:"the day the note is on, YYYY-MM-DD; today when left out"`
}

type completed struct {
	Complete bool   `json:"complete"       jsonschema:"true to mark the day complete, false to mark it not"`
	Date     string `json:"date,omitempty" jsonschema:"the day, YYYY-MM-DD; today in the account's time zone when left out"`
}

type completion struct {
	Date     string `json:"date"`
	Complete bool   `json:"complete"`
}

type copied struct {
	From string `json:"from,omitempty" jsonschema:"the day to copy, YYYY-MM-DD; the day before to when left out"`
	To   string `json:"to,omitempty"   jsonschema:"the day to copy onto, YYYY-MM-DD; today in the account's time zone when left out"`
}

type copying struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type activity struct {
	ActivityID int64  `json:"activityId"`
	Name       string `json:"name"`
}

type activities struct {
	Matched    int        `json:"matched"    jsonschema:"how many activities have every word of the query in their name"`
	Activities []activity `json:"activities" jsonschema:"the first of them, as many as a tool lists"`
}

type exercised struct {
	ActivityID int64   `json:"activityId"     jsonschema:"an activity, from search_activities"`
	Minutes    float64 `json:"minutes"        jsonschema:"how long the exercise lasted"`
	BurnedKcal float64 `json:"burnedKcal"     jsonschema:"the energy it burned: Cronometer is not asked to work it out"`
	Group      string  `json:"group"          jsonschema:"the name of one of the account's diary groups"`
	Date       string  `json:"date,omitempty" jsonschema:"the day, YYYY-MM-DD; today in the account's time zone when left out"`
}

type none struct{}

type metricUnit struct {
	UnitID int64  `json:"unitId"`
	Name   string `json:"name"`
}

type metric struct {
	MetricID int64        `json:"metricId"`
	Name     string       `json:"name"`
	Units    []metricUnit `json:"units"    jsonschema:"the units a reading of it may be in"`
}

type metrics struct {
	Metrics []metric `json:"metrics"`
}

type series struct {
	MetricID int64  `json:"metricId"       jsonschema:"what to read, from biometric_metrics"`
	UnitID   int64  `json:"unitId"         jsonschema:"the unit to read it in, one of the metric's"`
	From     string `json:"from,omitempty" jsonschema:"the first day, YYYY-MM-DD; thirty days before to when left out"`
	To       string `json:"to,omitempty"   jsonschema:"the last day, YYYY-MM-DD; today in the account's time zone when left out"`
}

type reading struct {
	Date  string  `json:"date"`
	Value float64 `json:"value"`
}

type readings struct {
	MetricID int64     `json:"metricId"`
	UnitID   int64     `json:"unitId"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Readings []reading `json:"readings" jsonschema:"one a day that has any: the average, of a day that has several"`
}

type measured struct {
	MetricID int64   `json:"metricId"       jsonschema:"what was measured, from biometric_metrics"`
	UnitID   int64   `json:"unitId"         jsonschema:"the unit the value is in, one of the metric's"`
	Value    float64 `json:"value"`
	Date     string  `json:"date,omitempty" jsonschema:"the day, YYYY-MM-DD; today in the account's time zone when left out"`
}

type recorded struct {
	EntryID string `json:"entryId"`
	Date    string `json:"date"`
}

type within struct {
	Query string `json:"query,omitempty" jsonschema:"words of a food's name, to list the foods that have them all; every food when left out"`
}

type usual struct {
	FoodID    int64   `json:"foodId"`
	Name      string  `json:"name"`
	Source    string  `json:"source,omitempty"`
	MeasureID int64   `json:"measureId"         jsonschema:"the measure of the serving the account last chose of it"`
	Measure   string  `json:"measure,omitempty"`
	Amount    float64 `json:"amount"            jsonschema:"that serving, as add_entry takes an amount"`
	Unit      string  `json:"unit"              jsonschema:"what amount counts: g or servings"`
	Rank      int64   `json:"rank"              jsonschema:"orders the foods by how often they are logged; no number of entries"`
}

type usuals struct {
	Foods []usual `json:"foods" jsonschema:"at most some fifty: the list is Cronometer's, and is no history of the diary"`
}

type extra struct {
	Name   string  `json:"name"   jsonschema:"a nutrient, by the name food and nutrition list it under"`
	Amount float64 `json:"amount" jsonschema:"how much one serving holds, in the nutrient's unit"`
}

type crafted struct {
	Name          string   `json:"name"`
	ServingName   string   `json:"servingName,omitempty"   jsonschema:"what one serving is called, a bar, a slice; serving when left out"`
	ServingGrams  float64  `json:"servingGrams"            jsonschema:"what one serving weighs"`
	Kcal          float64  `json:"kcal"                    jsonschema:"what one serving holds, as the rest"`
	ProteinG      float64  `json:"proteinG"`
	FatG          float64  `json:"fatG"`
	CarbsG        float64  `json:"carbsG"                  jsonschema:"all carbohydrates, fiber among them"`
	FiberG        float64  `json:"fiberG,omitempty"`
	SugarG        float64  `json:"sugarG,omitempty"`
	SodiumMg      float64  `json:"sodiumMg,omitempty"`
	SaturatedFatG float64  `json:"saturatedFatG,omitempty"`
	Nutrients     []extra  `json:"nutrients,omitempty"     jsonschema:"any other nutrient of the account's catalogue"`
	Barcodes      []string `json:"barcodes,omitempty"      jsonschema:"the product's barcodes, EAN, UPC or GTIN, as printed"`
}

type recrafted struct {
	FoodID          int64     `json:"foodId"                    jsonschema:"a food the account made"`
	Name            *string   `json:"name,omitempty"`
	ServingName     *string   `json:"servingName,omitempty"     jsonschema:"what one serving is called"`
	ServingGrams    *float64  `json:"servingGrams,omitempty"    jsonschema:"what one serving weighs; alone, it keeps what 100 g hold"`
	ServingQuantity *float64  `json:"servingQuantity,omitempty" jsonschema:"how many of its name one serving is, 2 for 2 cookies"`
	Kcal            *float64  `json:"kcal,omitempty"            jsonschema:"what one serving holds, as the rest"`
	ProteinG        *float64  `json:"proteinG,omitempty"`
	FatG            *float64  `json:"fatG,omitempty"`
	CarbsG          *float64  `json:"carbsG,omitempty"`
	FiberG          *float64  `json:"fiberG,omitempty"`
	SugarG          *float64  `json:"sugarG,omitempty"`
	SodiumMg        *float64  `json:"sodiumMg,omitempty"`
	SaturatedFatG   *float64  `json:"saturatedFatG,omitempty"`
	Nutrients       []extra   `json:"nutrients,omitempty"       jsonschema:"any other nutrient of the account's catalogue"`
	Barcodes        *[]string `json:"barcodes,omitempty"        jsonschema:"the product's barcodes, in place of those it has; none for an empty list"`
}

type gone struct {
	FoodID int64 `json:"foodId"`
}

type aim struct {
	Name   string   `json:"name"`
	Unit   string   `json:"unit,omitempty"`
	Min    *float64 `json:"min,omitempty"`
	Max    *float64 `json:"max,omitempty"`
	Custom bool     `json:"custom"         jsonschema:"set by the account, where Cronometer proposes one otherwise"`
}

type fixed struct {
	ProteinG  *float64 `json:"proteinG,omitempty"`
	FatG      *float64 `json:"fatG,omitempty"`
	NetCarbsG *float64 `json:"netCarbsG,omitempty"`
}

type shares struct {
	ProteinPct float64 `json:"proteinPct"`
	CarbsPct   float64 `json:"carbsPct"`
	FatPct     float64 `json:"fatPct"`
}

type aims struct {
	Mode              string   `json:"mode"                        jsonschema:"how the account sets its targets of protein, carbohydrates and fat: fixed, in grams; ratios, as shares of energy; or other"`
	Fixed             fixed    `json:"fixed"                       jsonschema:"the targets in grams, in force when mode is fixed"`
	Shares            *shares  `json:"shares,omitempty"            jsonschema:"the shares of the day's energy, in force when mode is ratios"`
	WeightGoalPerWeek *float64 `json:"weightGoalPerWeek,omitempty" jsonschema:"the weight to gain a week, to lose when negative; Cronometer works the day's energy target out from it"`
	WeightUnit        string   `json:"weightUnit,omitempty"`
	Nutrients         []aim    `json:"nutrients"                   jsonschema:"what the account aims at of each nutrient a day"`
	Schedules         any      `json:"schedules,omitempty"         jsonschema:"which template of targets is in force on each day of the week, as Cronometer gives it"`
	Templates         any      `json:"templates,omitempty"         jsonschema:"the account's templates of targets, as Cronometer gives them"`
	Warning           string   `json:"warning,omitempty"           jsonschema:"what could not be read for this answer; what a tool set is set all the same"`
}

type aimed struct {
	ProteinG          *float64 `json:"proteinG,omitempty"          jsonschema:"grams a day; for an account whose mode is fixed"`
	FatG              *float64 `json:"fatG,omitempty"`
	NetCarbsG         *float64 `json:"netCarbsG,omitempty"         jsonschema:"carbohydrates that are no fiber"`
	WeightGoalPerWeek *float64 `json:"weightGoalPerWeek,omitempty" jsonschema:"the weight to gain a week, to lose when negative, from -2 to 2 in the account's unit; it moves the day's energy target"`
	SodiumMgMin       *float64 `json:"sodiumMgMin,omitempty"`
	SodiumMgMax       *float64 `json:"sodiumMgMax,omitempty"`
}

type fasted struct {
	From string `json:"from,omitempty" jsonschema:"the first day, YYYY-MM-DD; thirty days before to when left out"`
	To   string `json:"to,omitempty"   jsonschema:"the last day, YYYY-MM-DD; today in the account's time zone when left out"`
}

type fasts struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Fasts any    `json:"fasts" jsonschema:"the fasts of those days, as Cronometer gives them"`
}

type fastingStats struct {
	Stats any `json:"stats" jsonschema:"what Cronometer sums the account's fasts up as, as it gives it"`
}

type removed struct {
	EntryIDs []string `json:"entryIds"       jsonschema:"the entries, by their entryId in diary"`
	Date     string   `json:"date,omitempty" jsonschema:"the day the entries are on, YYYY-MM-DD; today when left out"`
}

type done struct {
	Date    string   `json:"date"`
	Entries []string `json:"entryIds"`
}

// account is the tools' handlers, on one account.
type account struct {
	client *cronometer.Client
}

// Add adds the tools to server, for the account client is for.
func Add(server *mcp.Server, client *cronometer.Client) {
	handlers := account{client: client}
	reads := &mcp.ToolAnnotations{ReadOnlyHint: true}
	additive, destructive := false, true

	mcp.AddTool(server, &mcp.Tool{
		Name:        "diary",
		Description: "A day of the diary: its entries with what each holds, the diary groups, and the day's energy.",
		Annotations: reads,
	}, observed("diary", handlers.diary))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "nutrition",
		Description: "What was consumed on a day of every nutrient the account tracks.",
		Annotations: reads,
	}, observed("nutrition", handlers.nutrition))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_foods",
		Description: "Search Cronometer's foods, the account's own among them, best match first.",
		Annotations: reads,
	}, observed("search_foods", handlers.search))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "recent_foods",
		Description: "The foods the account logged lately, the latest first, each with the serving last chosen of it.",
		Annotations: reads,
	}, observed("recent_foods", handlers.recent))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "frequent_foods",
		Description: "The foods the account logs most often, the most often first, each with the serving last chosen of it.",
		Annotations: reads,
	}, observed("frequent_foods", handlers.frequent))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "food",
		Description: "A food's measures and nutrients.",
		Annotations: reads,
	}, observed("food", handlers.food))
	mcp.AddTool(server, &mcp.Tool{
		Name: "add_custom_food",
		Description: "Make a food of the account's own from what its label says one serving holds. " +
			"Answers with the food as food does.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("add_custom_food", handlers.craft))
	mcp.AddTool(server, &mcp.Tool{
		Name: "update_custom_food",
		Description: "Change a food the account made: its name, its serving, what a serving holds, its barcodes. " +
			"Every diary entry that has the food follows.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, observed("update_custom_food", handlers.recraft))
	mcp.AddTool(server, &mcp.Tool{
		Name: "delete_custom_food",
		Description: "Retire a food the account made: it leaves the searches, " +
			"and stays in the diary entries that have it.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, observed("delete_custom_food", handlers.retire))
	mcp.AddTool(server, &mcp.Tool{
		Name: "add_recipe",
		Description: "Make a recipe of the account's own from foods and their weights: " +
			"it holds what they hold. Answers with the recipe as food does.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("add_recipe", handlers.cook))
	mcp.AddTool(server, &mcp.Tool{
		Name: "update_recipe",
		Description: "Change a recipe the account made: its name, its ingredients, its serving, its notes. " +
			"Every diary entry that has the recipe follows.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, observed("update_recipe", handlers.recook))
	mcp.AddTool(server, &mcp.Tool{
		Name: "import_recipe",
		Description: "Have Cronometer read ingredients written as one would write them, match each line to a food " +
			"and a weight, and make a recipe of those it matched. Its matches are guesses: show them.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("import_recipe", handlers.importRecipe))
	mcp.AddTool(server, &mcp.Tool{
		Name: "delete_recipe",
		Description: "Retire a recipe or a saved meal the account made, which keeps the diary entries that have it; " +
			"or delete it forever, and those entries with it.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, observed("delete_recipe", handlers.discard))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "add_entry",
		Description: "Log an amount of a food in the diary.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("add_entry", handlers.add))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "update_entry",
		Description: "Change a food entry's amount or measure, or move it to another diary group.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, observed("update_entry", handlers.update))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "add_note",
		Description: "Write a note in a day of the diary.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("add_note", handlers.note))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "update_note",
		Description: "Replace the text of a note of the diary.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, observed("update_note", handlers.renote))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "set_day_complete",
		Description: "Mark a day of the diary as complete, or as not complete.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive, IdempotentHint: true},
	}, observed("set_day_complete", handlers.complete))
	mcp.AddTool(server, &mcp.Tool{
		Name: "copy_day",
		Description: "Add a day's entries to another day of the diary. " +
			"What that day already has stays: copying twice logs everything twice.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("copy_day", handlers.copy))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_activities",
		Description: "Search the activities an exercise can be logged as, by words of their name.",
		Annotations: reads,
	}, observed("search_activities", handlers.activities))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "add_exercise",
		Description: "Log an exercise in the diary, with the energy it burned.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("add_exercise", handlers.exercise))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "biometric_metrics",
		Description: "What an account can measure of its body, weight and body fat among them, each with its units.",
		Annotations: reads,
	}, observed("biometric_metrics", handlers.metrics))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "biometrics",
		Description: "The readings of one biometric from a day to another.",
		Annotations: reads,
	}, observed("biometrics", handlers.readings))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "add_biometric",
		Description: "Record a reading of a biometric in the diary.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
	}, observed("add_biometric", handlers.measure))
	mcp.AddTool(server, &mcp.Tool{
		Name: "targets",
		Description: "What the account aims at: its targets of protein, carbohydrates and fat, in grams or " +
			"as shares of energy, its weight goal, and its target of every nutrient.",
		Annotations: reads,
	}, observed("targets", handlers.targets))
	mcp.AddTool(server, &mcp.Tool{
		Name: "set_macro_targets",
		Description: "Set the account's targets in grams of protein, fat and net carbohydrates, its weight goal a week, " +
			"or its sodium. These are the person's real targets: read them with targets first, and confirm the new ones.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, observed("set_macro_targets", handlers.aim))
	mcp.AddTool(server, &mcp.Tool{
		Name: "set_macro_split",
		Description: "Set the shares of the day's energy the account aims to take from protein, carbohydrates and fat. " +
			"These are the person's real targets: read them with targets first, and confirm the new ones.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, observed("set_macro_split", handlers.split))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "fasts",
		Description: "The account's fasts from a day to another.",
		Annotations: reads,
	}, observed("fasts", handlers.fasts))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "fasting_stats",
		Description: "What Cronometer sums the account's fasts up as.",
		Annotations: reads,
	}, observed("fasting_stats", handlers.fastingStats))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "remove_entries",
		Description: "Remove entries of any kind from a day of the diary: all of those named, or none.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: false},
	}, observed("remove_entries", handlers.remove))
}

// observed is a tool's handler that logs each call: which tool, how it
// ended and how long it took, and nothing of what was asked or answered.
func observed[In, Out any](name string, handler mcp.ToolHandlerFor[In, Out]) mcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, request *mcp.CallToolRequest, input In) (*mcp.CallToolResult, Out, error) {
		started := time.Now()
		result, out, err := handler(ctx, request, input)

		// What the person is told is what to do next: asked again as it
		// is, a change that was made is made twice.
		if errors.Is(err, cronometer.ErrUnconfirmed) {
			err = fmt.Errorf("%w. It may be done: read what the account has before asking for it again", err)
		}

		slog.InfoContext(
			ctx,
			"tool called",
			slog.String(
				"tool",
				name,
			),
			slog.String("outcome", outcome(err)),
			slog.Duration("duration", time.Since(started)),
		)

		return result, out, err
	}
}

// outcome is how a call ended, as one word.
func outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, cronometer.ErrUnconfirmed):
		return "unconfirmed"
	case errors.Is(err, cronometer.ErrArgument):
		return "argument"
	case errors.Is(err, cronometer.ErrCredentials):
		return "credentials"
	case errors.Is(err, cronometer.ErrRefused):
		return "refused"
	case errors.Is(err, cronometer.ErrAnswer):
		return "answer"
	default:
		return "failed"
	}
}

// day is the day a tool was given, or today in the account's time zone.
func (a account) day(ctx context.Context, text string) (cronometer.Day, error) {
	if text == "" {
		today, _, err := a.client.Now(ctx)
		if err != nil {
			return cronometer.Day{}, fmt.Errorf("today: %w", err)
		}

		return today, nil
	}

	given, err := cronometer.ParseDay(text)
	if err != nil {
		return cronometer.Day{}, fmt.Errorf("date: %w", err)
	}

	return given, nil
}

// group is the number of the diary group of that name, among those the
// account shows. Names are compared as they read: no case, no outer space.
func (a account) group(ctx context.Context, name string) (cronometer.Group, error) {
	groups, err := a.client.Groups(ctx)
	if err != nil {
		return cronometer.Group{}, fmt.Errorf("the diary groups: %w", err)
	}

	var (
		found []cronometer.Group
		names []string
	)

	for _, candidate := range groups {
		if !candidate.Enabled {
			continue
		}

		names = append(names, candidate.Name)

		if strings.EqualFold(strings.TrimSpace(candidate.Name), strings.TrimSpace(name)) {
			found = append(found, candidate)
		}
	}

	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return cronometer.Group{}, fmt.Errorf("%w: no diary group %q; the account's are %s",
			cronometer.ErrArgument, name, strings.Join(names, ", "))
	default:
		return cronometer.Group{}, fmt.Errorf("%w: the account has %d diary groups named %q",
			cronometer.ErrArgument, len(found), name)
	}
}

func (a account) diary(ctx context.Context, _ *mcp.CallToolRequest, input day) (*mcp.CallToolResult, diary, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, diary{}, err
	}

	read, err := a.client.Diary(ctx, date)
	if err != nil {
		return nil, diary{}, fmt.Errorf("the diary of %s: %w", date, err)
	}

	out := diary{Date: read.Day.String(), Groups: []group{}, Entries: []entry{}}
	names := map[int]string{}

	for _, known := range read.Groups {
		names[known.Number] = known.Name

		if known.Enabled {
			out.Groups = append(out.Groups, group{Name: known.Name})
		}
	}

	for _, line := range read.Entries {
		listed := entry{
			EntryID: entryID(line.Ref()), Kind: line.Kind, Name: line.Name, Group: names[line.Group],
			FoodID: line.FoodID, MeasureID: line.MeasureID, Measure: line.Measure, Amount: round(line.Amount),
			Text: line.Text, ActivityID: line.ActivityID, Minutes: round(line.Minutes), BurnedKcal: round(line.Burned),
			MetricID: line.MetricID, UnitID: line.UnitID,
		}

		switch line.Kind {
		case cronometer.KindServing:
			listed.Unit = unit(line.Servings)
		case cronometer.KindBiometric:
			value := round(line.Value)
			listed.Value, listed.Unit = &value, line.Unit
		}

		if held := line.Macros; held != nil {
			kcal, protein, carbs, fat := round(held.Energy), round(held.Protein), round(held.Carbs), round(held.Fat)
			listed.Kcal, listed.ProteinG, listed.CarbsG, listed.FatG = &kcal, &protein, &carbs, &fat
		}

		out.Entries = append(out.Entries, listed)
	}

	if read.Energy != nil {
		out.Energy = &energy{
			TargetKcal:    round(read.Energy.Target),
			ConsumedKcal:  round(read.Energy.Consumed),
			RemainingKcal: round(read.Energy.Target - read.Energy.Consumed),
		}
	}

	return nil, out, nil
}

func (a account) nutrition(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input day,
) (*mcp.CallToolResult, nutrition, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, nutrition{}, err
	}

	read, err := a.client.Nutrition(ctx, date)
	if err != nil {
		return nil, nutrition{}, fmt.Errorf("the nutrition of %s: %w", date, err)
	}

	return nil, nutrition{Date: read.Day.String(), Nutrients: contents(read.Nutrients)}, nil
}

func (a account) search(ctx context.Context, _ *mcp.CallToolRequest, input query) (*mcp.CallToolResult, hits, error) {
	found, err := a.client.Search(ctx, input.Query)
	if err != nil {
		return nil, hits{}, fmt.Errorf("the search: %w", err)
	}

	out := hits{Foods: []hit{}}
	for _, one := range found {
		out.Foods = append(out.Foods, hit{
			FoodID: one.ID, Name: one.Name, Source: one.Source, MeasureID: one.MeasureID, Measure: one.Measure,
		})
	}

	return nil, out, nil
}

func (a account) recent(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input within,
) (*mcp.CallToolResult, usuals, error) {
	return a.remembered(ctx, input, false)
}

func (a account) frequent(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input within,
) (*mcp.CallToolResult, usuals, error) {
	return a.remembered(ctx, input, true)
}

// remembered is the foods Cronometer remembers the account logging, the
// latest first, or the most often logged first: those that rank the same
// stay the latest first.
func (a account) remembered(ctx context.Context, input within, byRank bool) (*mcp.CallToolResult, usuals, error) {
	foods, err := a.client.Recent(ctx)
	if err != nil {
		return nil, usuals{}, fmt.Errorf("the foods logged lately: %w", err)
	}

	if byRank {
		slices.SortStableFunc(foods, func(one, other cronometer.Remembered) int {
			return cmp.Compare(other.Count, one.Count)
		})
	}

	words := strings.Fields(strings.ToLower(input.Query))
	out := usuals{Foods: []usual{}}

	for _, food := range foods {
		name := strings.ToLower(food.Name)

		if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(name, word) }) {
			continue
		}

		out.Foods = append(out.Foods, usual{
			FoodID: food.FoodID, Name: food.Name, Source: food.Source, MeasureID: food.MeasureID,
			Measure: food.Measure, Amount: round(food.Amount), Unit: unit(food.Servings), Rank: food.Count,
		})
	}

	return nil, out, nil
}

func (a account) food(ctx context.Context, _ *mcp.CallToolRequest, input foodID) (*mcp.CallToolResult, food, error) {
	out, err := a.described(ctx, input.FoodID)

	return nil, out, err
}

// extras is what a tool was given of the nutrients it has no field for, by
// their ids in the account's catalogue. A name is one nutrient's, whatever
// its case.
func (a account) extras(ctx context.Context, given []extra, into map[int64]float64) error {
	if len(given) == 0 {
		return nil
	}

	catalogue, err := a.client.Nutrients(ctx)
	if err != nil {
		return fmt.Errorf("the nutrients: %w", err)
	}

	for _, one := range given {
		var found []int64

		for _, known := range catalogue {
			if strings.EqualFold(strings.TrimSpace(known.Name), strings.TrimSpace(one.Name)) {
				found = append(found, known.ID)
			}
		}

		switch {
		case len(found) == 0:
			return fmt.Errorf("%w: no nutrient named %q; food lists a food's nutrients by their names",
				cronometer.ErrArgument, one.Name)
		case len(found) > 1:
			return fmt.Errorf("%w: %d nutrients are named %q", cronometer.ErrArgument, len(found), one.Name)
		}

		if _, twice := into[found[0]]; twice {
			return fmt.Errorf("%w: %s is given twice", cronometer.ErrArgument, one.Name)
		}

		into[found[0]] = one.Amount
	}

	return nil
}

func (a account) craft(ctx context.Context, _ *mcp.CallToolRequest, input crafted) (*mcp.CallToolResult, food, error) {
	nutrients := map[int64]float64{
		cronometer.NutrientEnergy: input.Kcal, cronometer.NutrientProtein: input.ProteinG,
		cronometer.NutrientFat: input.FatG, cronometer.NutrientCarbs: input.CarbsG,
		cronometer.NutrientFiber: input.FiberG, cronometer.NutrientSugar: input.SugarG,
		cronometer.NutrientSodium: input.SodiumMg, cronometer.NutrientSaturatedFat: input.SaturatedFatG,
	}

	if err := a.extras(ctx, input.Nutrients, nutrients); err != nil {
		return nil, food{}, err
	}

	serving := input.ServingName
	if strings.TrimSpace(serving) == "" {
		serving = ownServing
	}

	made, err := a.client.AddFood(ctx, cronometer.CustomFood{
		Name: input.Name, Serving: serving, Grams: input.ServingGrams, Nutrients: nutrients, Barcodes: input.Barcodes,
	})
	if err != nil {
		return nil, food{}, fmt.Errorf("making %q: %w", input.Name, err)
	}

	return nil, a.after(ctx, made, input.Name, "the food is made"), nil
}

func (a account) recraft(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input recrafted,
) (*mcp.CallToolResult, food, error) {
	nutrients := map[int64]float64{}

	for nutrient, amount := range map[int64]*float64{
		cronometer.NutrientEnergy: input.Kcal, cronometer.NutrientProtein: input.ProteinG,
		cronometer.NutrientFat: input.FatG, cronometer.NutrientCarbs: input.CarbsG,
		cronometer.NutrientFiber: input.FiberG, cronometer.NutrientSugar: input.SugarG,
		cronometer.NutrientSodium: input.SodiumMg, cronometer.NutrientSaturatedFat: input.SaturatedFatG,
	} {
		if amount != nil {
			nutrients[nutrient] = *amount
		}
	}

	if err := a.extras(ctx, input.Nutrients, nutrients); err != nil {
		return nil, food{}, err
	}

	err := a.client.ChangeFood(ctx, input.FoodID, cronometer.FoodChange{
		Name: input.Name, Serving: input.ServingName, Grams: input.ServingGrams, Quantity: input.ServingQuantity,
		Nutrients: nutrients, Barcodes: input.Barcodes,
	})
	if err != nil {
		return nil, food{}, fmt.Errorf("changing food %d: %w", input.FoodID, err)
	}

	return nil, a.after(ctx, input.FoodID, "", "the food is changed"), nil
}

func (a account) retire(ctx context.Context, _ *mcp.CallToolRequest, input foodID) (*mcp.CallToolResult, gone, error) {
	if err := a.client.RetireFood(ctx, input.FoodID); err != nil {
		return nil, gone{}, fmt.Errorf("retiring food %d: %w", input.FoodID, err)
	}

	return nil, gone(input), nil
}

// mixed is ingredients as the client takes them.
func mixed(given []ingredient) []cronometer.Ingredient {
	ingredients := make([]cronometer.Ingredient, 0, len(given))
	for _, one := range given {
		ingredients = append(ingredients, cronometer.Ingredient(one))
	}

	return ingredients
}

func (a account) cook(ctx context.Context, _ *mcp.CallToolRequest, input cooked) (*mcp.CallToolResult, food, error) {
	serving := input.ServingName
	if strings.TrimSpace(serving) == "" {
		serving = ownServing
	}

	made, err := a.client.AddRecipe(ctx, cronometer.Recipe{
		Name: input.Name, Ingredients: mixed(input.Ingredients), Serving: serving, Grams: input.ServingGrams,
		Notes: input.Notes,
	})
	if err != nil {
		return nil, food{}, fmt.Errorf("making %q: %w", input.Name, err)
	}

	return nil, a.after(ctx, made, input.Name, "the recipe is made"), nil
}

func (a account) recook(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input recooked,
) (*mcp.CallToolResult, food, error) {
	err := a.client.ChangeRecipe(ctx, input.FoodID, cronometer.RecipeChange{
		Name: input.Name, Ingredients: mixed(input.Ingredients), Grams: input.ServingGrams, Notes: input.Notes,
	})
	if err != nil {
		return nil, food{}, fmt.Errorf("changing recipe %d: %w", input.FoodID, err)
	}

	return nil, a.after(ctx, input.FoodID, "", "the recipe is changed"), nil
}

// matches is lines of ingredients as a tool gives them.
func matches(read []cronometer.Match) []match {
	out := make([]match, 0, len(read))
	for _, one := range read {
		out = append(out, match{
			Line: one.Line, Read: one.Read, FoodID: one.FoodID, MeasureID: one.MeasureID, Grams: round(one.Grams),
			Sized: one.Sized, Others: one.Others,
		})
	}

	return out
}

func (a account) importRecipe(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input importing,
) (*mcp.CallToolResult, imported, error) {
	// Cronometer reads in its own time, and is not waited for without end.
	// The reading alone: the recipe made of it has the time its caller
	// gives, since one cut short is one made and reported as not.
	reading, cancel := context.WithTimeout(ctx, patience)
	read, err := a.client.ImportRecipe(reading, input.Ingredients)

	cancel()

	if err != nil {
		return nil, imported{}, fmt.Errorf("reading the ingredients: %w", err)
	}

	out := imported{Name: read.Name, Matched: matches(read.Matched), Unmatched: matches(read.Unmatched)}

	if strings.TrimSpace(input.Name) != "" {
		out.Name = input.Name
	}

	if input.ReadOnly {
		return nil, out, nil
	}

	if strings.TrimSpace(out.Name) == "" {
		out.Name = "Imported recipe"
	}

	ingredients := make([]cronometer.Ingredient, 0, len(read.Matched))
	for _, one := range read.Matched {
		ingredients = append(ingredients, one.Ingredient())
	}

	made, err := a.client.AddRecipe(
		ctx,
		cronometer.Recipe{Name: out.Name, Ingredients: ingredients, Serving: ownServing},
	)
	if err != nil {
		return nil, imported{}, fmt.Errorf("making %q of the ingredients read: %w", out.Name, err)
	}

	recipe := a.after(ctx, made, out.Name, "the recipe is made")
	out.Recipe = &recipe

	return nil, out, nil
}

func (a account) discard(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input discarded,
) (*mcp.CallToolResult, discarding, error) {
	if err := a.client.RemoveRecipe(ctx, input.FoodID, input.Forever); err != nil {
		return nil, discarding{}, fmt.Errorf("removing recipe %d: %w", input.FoodID, err)
	}

	out := discarding{FoodID: input.FoodID, Forever: input.Forever}

	// The application takes a recipe it deleted out of the foods logged
	// lately. The recipe is deleted whether or not that follows.
	if input.Forever {
		if err := a.client.Forget(ctx, input.FoodID); err != nil {
			out.Warning = "the recipe is deleted, and is still among the foods logged lately"
		}
	}

	return nil, out, nil
}

// after is a food a tool has just made or changed, as a tool gives one. It
// is read for the answer, and when that reading fails the answer is the
// food's id with a warning: what was done is not answered as not done,
// which would have it done again.
func (a account) after(ctx context.Context, foodID int64, name, done string) food {
	out, err := a.described(ctx, foodID)
	if err == nil {
		return out
	}

	return food{
		FoodID: foodID, Name: name, Measures: []measure{}, Nutrients: []content{},
		Warning: done + ", and could not be read for this answer: " + err.Error(),
	}
}

// described is a food as a tool gives one.
func (a account) described(ctx context.Context, foodID int64) (food, error) {
	read, err := a.client.Food(ctx, foodID)
	if err != nil {
		return food{}, fmt.Errorf("food %d: %w", foodID, err)
	}

	out := food{
		FoodID: read.ID, Name: read.Name, Source: read.Source, DefaultMeasureID: read.DefaultMeasureID,
		Measures: []measure{}, Per: "100 g", Nutrients: contents(read.Nutrients),
	}

	for _, one := range read.Ingredients {
		out.Ingredients = append(out.Ingredients, ingredient(one))
	}

	for _, one := range read.Measures {
		out.Measures = append(out.Measures, measure{
			MeasureID: one.ID, Name: one.Name, Quantity: one.Quantity, Grams: one.Grams, Servings: one.Servings,
		})

		if one.Servings && one.ID == read.DefaultMeasureID {
			out.Per = "1 serving"
		}
	}

	return out, nil
}

// when is the day and the time a tool was given, and for the one it was
// not, what it is now in the account's time zone. A day and a time that are
// both given need no now, which an account with no time zone does not have.
func (a account) when(ctx context.Context, date, clock string) (cronometer.Day, cronometer.Clock, error) {
	var (
		day    cronometer.Day
		moment cronometer.Clock
		err    error
	)

	if date == "" || clock == "" {
		if day, moment, err = a.client.Now(ctx); err != nil {
			return cronometer.Day{}, cronometer.Clock{}, fmt.Errorf("now: %w", err)
		}
	}

	if date != "" {
		if day, err = cronometer.ParseDay(date); err != nil {
			return cronometer.Day{}, cronometer.Clock{}, fmt.Errorf("date: %w", err)
		}
	}

	if clock != "" {
		if moment, err = cronometer.ParseClock(clock); err != nil {
			return cronometer.Day{}, cronometer.Clock{}, fmt.Errorf("time: %w", err)
		}
	}

	return day, moment, nil
}

func (a account) add(ctx context.Context, _ *mcp.CallToolRequest, input added) (*mcp.CallToolResult, logged, error) {
	date, clock, err := a.when(ctx, input.Date, input.Time)
	if err != nil {
		return nil, logged{}, err
	}

	into, err := a.group(ctx, input.Group)
	if err != nil {
		return nil, logged{}, err
	}

	servingID, err := a.client.Add(ctx, cronometer.Serving{
		Day:       date,
		Time:      clock,
		Group:     into.Number,
		FoodID:    input.FoodID,
		MeasureID: input.MeasureID,
		Amount:    input.Amount,
	})
	if err != nil {
		return nil, logged{}, fmt.Errorf("logging food %d on %s: %w", input.FoodID, date, err)
	}

	return nil, logged{EntryID: servingID, Date: date.String(), Group: into.Name}, nil
}

func (a account) note(ctx context.Context, _ *mcp.CallToolRequest, input noted) (*mcp.CallToolResult, logged, error) {
	date, clock, err := a.when(ctx, input.Date, input.Time)
	if err != nil {
		return nil, logged{}, err
	}

	into, err := a.group(ctx, input.Group)
	if err != nil {
		return nil, logged{}, err
	}

	noteID, err := a.client.AddNote(ctx, cronometer.Note{Day: date, Time: clock, Group: into.Number, Text: input.Text})
	if err != nil {
		return nil, logged{}, fmt.Errorf("writing a note on %s: %w", date, err)
	}

	return nil, logged{
		EntryID: entryID(cronometer.Ref{Kind: cronometer.KindNote, ID: noteID}), Date: date.String(), Group: into.Name,
	}, nil
}

func (a account) renote(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input renoted,
) (*mcp.CallToolResult, done, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, done{}, err
	}

	named, err := ref(input.EntryID)
	if err != nil {
		return nil, done{}, err
	}

	if named.Kind != cronometer.KindNote {
		return nil, done{}, fmt.Errorf("%w: entry %s is no note", cronometer.ErrArgument, input.EntryID)
	}

	if err = a.client.ChangeNote(ctx, date, named.ID, input.Text); err != nil {
		return nil, done{}, fmt.Errorf("changing note %s of %s: %w", input.EntryID, date, err)
	}

	return nil, done{Date: date.String(), Entries: []string{input.EntryID}}, nil
}

func (a account) complete(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input completed,
) (*mcp.CallToolResult, completion, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, completion{}, err
	}

	if err = a.client.Complete(ctx, date, input.Complete); err != nil {
		return nil, completion{}, fmt.Errorf("marking %s: %w", date, err)
	}

	return nil, completion{Date: date.String(), Complete: input.Complete}, nil
}

func (a account) copy(ctx context.Context, _ *mcp.CallToolRequest, input copied) (*mcp.CallToolResult, copying, error) {
	onto, err := a.day(ctx, input.To)
	if err != nil {
		return nil, copying{}, err
	}

	from := onto.Add(-1)

	if input.From != "" {
		if from, err = cronometer.ParseDay(input.From); err != nil {
			return nil, copying{}, fmt.Errorf("from: %w", err)
		}
	}

	if err = a.client.Copy(ctx, from, onto); err != nil {
		return nil, copying{}, fmt.Errorf("copying %s onto %s: %w", from, onto, err)
	}

	return nil, copying{From: from.String(), To: onto.String()}, nil
}

func (a account) activities(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input query,
) (*mcp.CallToolResult, activities, error) {
	words := strings.Fields(strings.ToLower(input.Query))
	if len(words) == 0 {
		return nil, activities{}, fmt.Errorf("%w: an empty query", cronometer.ErrArgument)
	}

	known, err := a.client.Activities(ctx)
	if err != nil {
		return nil, activities{}, fmt.Errorf("the activities: %w", err)
	}

	out := activities{Activities: []activity{}}

	for _, one := range known {
		name := strings.ToLower(one.Name)

		if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(name, word) }) {
			continue
		}

		out.Matched++

		if out.Matched <= listed {
			out.Activities = append(out.Activities, activity{ActivityID: one.ID, Name: one.Name})
		}
	}

	return nil, out, nil
}

func (a account) exercise(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input exercised,
) (*mcp.CallToolResult, logged, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, logged{}, err
	}

	into, err := a.group(ctx, input.Group)
	if err != nil {
		return nil, logged{}, err
	}

	exerciseID, err := a.client.AddExercise(ctx, cronometer.Exercise{
		Day: date, Group: into.Number, ActivityID: input.ActivityID, Minutes: input.Minutes, Burned: input.BurnedKcal,
	})
	if err != nil {
		return nil, logged{}, fmt.Errorf("logging activity %d on %s: %w", input.ActivityID, date, err)
	}

	return nil, logged{
		EntryID: entryID(cronometer.Ref{Kind: cronometer.KindExercise, ID: exerciseID}),
		Date:    date.String(), Group: into.Name,
	}, nil
}

func (a account) metrics(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, metrics, error) {
	known, err := a.client.Metrics(ctx)
	if err != nil {
		return nil, metrics{}, fmt.Errorf("the metrics: %w", err)
	}

	out := metrics{Metrics: []metric{}}

	for _, one := range known {
		listed := metric{MetricID: one.ID, Name: one.Name, Units: []metricUnit{}}

		for _, unit := range one.Units {
			listed.Units = append(listed.Units, metricUnit{UnitID: unit.ID, Name: unit.Name})
		}

		out.Metrics = append(out.Metrics, listed)
	}

	return nil, out, nil
}

func (a account) readings(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input series,
) (*mcp.CallToolResult, readings, error) {
	until, err := a.day(ctx, input.To)
	if err != nil {
		return nil, readings{}, err
	}

	from := until.Add(-month)

	if input.From != "" {
		if from, err = cronometer.ParseDay(input.From); err != nil {
			return nil, readings{}, fmt.Errorf("from: %w", err)
		}
	}

	read, err := a.client.Biometrics(ctx, input.MetricID, input.UnitID, from, until)
	if err != nil {
		return nil, readings{}, fmt.Errorf("metric %d from %s to %s: %w", input.MetricID, from, until, err)
	}

	out := readings{
		MetricID: input.MetricID, UnitID: input.UnitID, From: from.String(), To: until.String(), Readings: []reading{},
	}

	for _, one := range read {
		out.Readings = append(out.Readings, reading{Date: one.Day.String(), Value: round(one.Value)})
	}

	return nil, out, nil
}

func (a account) measure(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input measured,
) (*mcp.CallToolResult, recorded, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, recorded{}, err
	}

	biometricID, err := a.client.AddBiometric(ctx, cronometer.Biometric{
		Day: date, MetricID: input.MetricID, UnitID: input.UnitID, Value: input.Value,
	})
	if err != nil {
		return nil, recorded{}, fmt.Errorf("recording metric %d on %s: %w", input.MetricID, date, err)
	}

	return nil, recorded{
		EntryID: entryID(cronometer.Ref{Kind: cronometer.KindBiometric, ID: biometricID}), Date: date.String(),
	}, nil
}

// loose is an answer Cronometer gave in a shape this server does not read
// into, as a tool gives it on: its numbers as they are written, which a
// float would change past its sixteen digits.
func loose(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var given any

	if err := decoder.Decode(&given); err != nil {
		return nil, fmt.Errorf("%w: %w", cronometer.ErrAnswer, err)
	}

	return given, nil
}

// aims is the account's targets as a tool gives them: from its
// preferences and from the nutrients' own targets, the two places they are
// set in.
func (a account) aims(ctx context.Context) (aims, error) {
	set, err := a.client.MacroTargets(ctx)
	if err != nil {
		return aims{}, fmt.Errorf("the targets: %w", err)
	}

	out := aims{
		Mode:              modeOther,
		Fixed:             fixed{ProteinG: set.Protein, FatG: set.Fat, NetCarbsG: set.NetCarbs},
		WeightGoalPerWeek: set.WeightGoal, WeightUnit: set.WeightUnit, Nutrients: []aim{},
	}

	switch set.Mode {
	case cronometer.ModeFixed:
		out.Mode = "fixed"
	case cronometer.ModeRatios:
		out.Mode = "ratios"
	}

	if set.ProteinShare != nil && set.CarbsShare != nil && set.FatShare != nil {
		out.Shares = &shares{
			ProteinPct: round(*set.ProteinShare), CarbsPct: round(*set.CarbsShare), FatPct: round(*set.FatShare),
		}
	}

	if out.Nutrients, err = a.nutrientAims(ctx); err != nil {
		return aims{}, err
	}

	return out, nil
}

// afterSetting is the account's targets as a tool gives them when it has
// just set some. They are read for the answer, and when that reading fails
// the answer says that they are set: what was done is not answered as not
// done.
func (a account) afterSetting(ctx context.Context, done string) aims {
	out, err := a.aims(ctx)
	if err == nil {
		return out
	}

	return aims{
		Mode: modeOther, Nutrients: []aim{},
		Warning: done + ", and could not be read for this answer: " + err.Error(),
	}
}

// nutrientAims is what the account aims at of each nutrient, by the
// nutrient's name in the account's catalogue. One the catalogue has no name
// for is listed by its number.
func (a account) nutrientAims(ctx context.Context) ([]aim, error) {
	targets, err := a.client.Targets(ctx)
	if err != nil {
		return nil, fmt.Errorf("the targets: %w", err)
	}

	catalogue, err := a.client.Nutrients(ctx)
	if err != nil {
		return nil, fmt.Errorf("the nutrients: %w", err)
	}

	out := make([]aim, 0, len(targets))

	for _, target := range targets {
		named := aim{
			Name: fmt.Sprintf(
				"nutrient %d",
				target.NutrientID,
			),
			Min:    target.Min,
			Max:    target.Max,
			Custom: target.Custom,
		}

		for _, nutrient := range catalogue {
			if nutrient.ID == target.NutrientID {
				named.Name, named.Unit = nutrient.Name, nutrient.Unit
			}
		}

		out = append(out, named)
	}

	return out, nil
}

func (a account) targets(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, aims, error) {
	out, err := a.aims(ctx)
	if err != nil {
		return nil, aims{}, err
	}

	// The schedules and the templates are Cronometer's to shape, and no
	// source says how: the targets are answered without one that cannot be
	// read, and say so.
	var missing []string

	for what, read := range map[string]func(context.Context) (json.RawMessage, error){
		"schedules": a.client.MacroSchedules, "templates": a.client.MacroTemplates,
	} {
		given, readErr := a.passedOn(ctx, read)
		if readErr != nil {
			missing = append(missing, "the "+what+" of the targets could not be read: "+readErr.Error())

			continue
		}

		if what == "schedules" {
			out.Schedules = given
		} else {
			out.Templates = given
		}
	}

	slices.Sort(missing)
	out.Warning = strings.Join(missing, "; ")

	return nil, out, nil
}

// passedOn is an answer of Cronometer's that a tool gives on as it came.
func (account) passedOn(
	ctx context.Context,
	read func(context.Context) (json.RawMessage, error),
) (any, error) {
	raw, err := read(ctx)
	if err != nil {
		return nil, err
	}

	return loose(raw)
}

func (a account) aim(ctx context.Context, _ *mcp.CallToolRequest, input aimed) (*mcp.CallToolResult, aims, error) {
	err := a.client.SetTargets(ctx, cronometer.FixedTargets{
		Protein: input.ProteinG, Fat: input.FatG, NetCarbs: input.NetCarbsG, WeightGoal: input.WeightGoalPerWeek,
		SodiumMin: input.SodiumMgMin, SodiumMax: input.SodiumMgMax,
	})
	if err != nil {
		return nil, aims{}, fmt.Errorf("setting the targets: %w", err)
	}

	return nil, a.afterSetting(ctx, "the targets are set"), nil
}

func (a account) split(ctx context.Context, _ *mcp.CallToolRequest, input shares) (*mcp.CallToolResult, aims, error) {
	if err := a.client.SetShares(ctx, input.ProteinPct, input.CarbsPct, input.FatPct); err != nil {
		return nil, aims{}, fmt.Errorf("setting the shares: %w", err)
	}

	return nil, a.afterSetting(ctx, "the shares are set"), nil
}

func (a account) fasts(ctx context.Context, _ *mcp.CallToolRequest, input fasted) (*mcp.CallToolResult, fasts, error) {
	until, err := a.day(ctx, input.To)
	if err != nil {
		return nil, fasts{}, err
	}

	from := until.Add(-month)

	if input.From != "" {
		if from, err = cronometer.ParseDay(input.From); err != nil {
			return nil, fasts{}, fmt.Errorf("from: %w", err)
		}
	}

	read, err := a.client.Fasts(ctx, from, until)
	if err != nil {
		return nil, fasts{}, fmt.Errorf("the fasts from %s to %s: %w", from, until, err)
	}

	out := fasts{From: from.String(), To: until.String()}

	if out.Fasts, err = loose(read); err != nil {
		return nil, fasts{}, err
	}

	return nil, out, nil
}

func (a account) fastingStats(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	_ none,
) (*mcp.CallToolResult, fastingStats, error) {
	read, err := a.client.FastingStats(ctx)
	if err != nil {
		return nil, fastingStats{}, fmt.Errorf("the fasts summed up: %w", err)
	}

	stats, err := loose(read)
	if err != nil {
		return nil, fastingStats{}, err
	}

	return nil, fastingStats{Stats: stats}, nil
}

func (a account) update(ctx context.Context, _ *mcp.CallToolRequest, input updated) (*mcp.CallToolResult, done, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, done{}, err
	}

	named, err := ref(input.EntryID)
	if err != nil {
		return nil, done{}, err
	}

	if named.Kind != cronometer.KindServing {
		return nil, done{}, fmt.Errorf("%w: entry %s is no food entry", cronometer.ErrArgument, input.EntryID)
	}

	change := cronometer.Change{Amount: input.Amount, MeasureID: input.MeasureID}

	if input.Group != nil {
		into, groupErr := a.group(ctx, *input.Group)
		if groupErr != nil {
			return nil, done{}, groupErr
		}

		change.Group = &into.Number
	}

	if err = a.client.Change(ctx, date, named.ID, change); err != nil {
		return nil, done{}, fmt.Errorf("changing entry %s of %s: %w", input.EntryID, date, err)
	}

	return nil, done{Date: date.String(), Entries: []string{input.EntryID}}, nil
}

func (a account) remove(ctx context.Context, _ *mcp.CallToolRequest, input removed) (*mcp.CallToolResult, done, error) {
	date, err := a.day(ctx, input.Date)
	if err != nil {
		return nil, done{}, err
	}

	refs := make([]cronometer.Ref, 0, len(input.EntryIDs))

	for _, given := range input.EntryIDs {
		named, refErr := ref(given)
		if refErr != nil {
			return nil, done{}, refErr
		}

		refs = append(refs, named)
	}

	if err = a.client.Remove(ctx, date, refs...); err != nil {
		return nil, done{}, fmt.Errorf("removing from %s: %w", date, err)
	}

	return nil, done{Date: date.String(), Entries: input.EntryIDs}, nil
}

// separator is what an entry id has between an entry's kind and its
// number.
const separator = ":"

// entryID is an entry's name as a tool gives it: a serving's number, as
// Cronometer has it, and any other entry's behind its kind, since two
// entries of different kinds may have the same number.
func entryID(named cronometer.Ref) string {
	if named.ID == "" || named.Kind == cronometer.KindServing {
		return named.ID
	}

	return strings.ToLower(named.Kind) + separator + named.ID
}

// ref is the entry a tool was given by its entry id.
func ref(given string) (cronometer.Ref, error) {
	kind, number, qualified := strings.Cut(given, separator)
	if !qualified {
		return cronometer.Ref{Kind: cronometer.KindServing, ID: given}, nil
	}

	for _, known := range []string{
		cronometer.KindServing, cronometer.KindExercise, cronometer.KindNote, cronometer.KindBiometric,
	} {
		if strings.EqualFold(kind, known) {
			return cronometer.Ref{Kind: known, ID: number}, nil
		}
	}

	return cronometer.Ref{}, fmt.Errorf("%w: %q is no entry id", cronometer.ErrArgument, given)
}

// contents is nutrients as a tool lists them. One the account's catalogue
// has no name for is listed by its number.
func contents(held []cronometer.Content) []content {
	out := make([]content, 0, len(held))

	for _, one := range held {
		name := one.Name
		if name == "" {
			name = fmt.Sprintf("nutrient %d", one.ID)
		}

		out = append(out, content{Name: name, Amount: round(one.Amount), Unit: one.Unit, Category: one.Category})
	}

	return out
}

func unit(servings bool) string {
	if servings {
		return unitServings
	}

	return unitGrams
}

// round is an amount to the hundredth.
func round(amount float64) float64 { return math.Round(amount*hundredth) / hundredth }
