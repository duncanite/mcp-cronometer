package cronometer

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// The ways an account sets its targets of protein, carbohydrates and fat,
// as its preferences number them.
const (
	// ModeFixed is targets given in grams.
	ModeFixed = "0"
	// ModeRatios is targets given as shares of the day's energy.
	ModeRatios = "6"
)

// The preferences the targets are kept in. A target in grams is kept twice,
// under its name and under that name with max after it.
const (
	prefMode       = "macroIndex"
	prefProtein    = "targets.fixed.protein"
	prefFat        = "targets.fixed.fats"
	prefNetCarbs   = "targets.fixed.net.carbs"
	prefWeightGoal = "weightGoal"
	prefWeightUnit = "weightUnit"
	prefShareOfP   = "macroProtein"
	prefShareOfC   = "macroCarbs"
	prefShareOfF   = "macroLipids"
	twin           = ".max"
	// What the targets may be: grams of a nutrient, of the body's weight a
	// week, in the account's unit, and milligrams of sodium.
	mostGrams  = 1000
	mostGoal   = 2
	mostSodium = 20000
	allOfIt    = 100
	// near is how far from the whole three shares may add up.
	near = 0.01
)

// Target is what an account aims at of a nutrient, a day.
type Target struct {
	NutrientID int64
	// Min and Max are the least and the most; nil for a bound not set.
	Min *float64
	Max *float64
	// Custom is whether the account set the target, where Cronometer
	// proposes one otherwise.
	Custom bool
}

// MacroTargets is how an account sets its targets of protein,
// carbohydrates and fat. It holds both ways, of which Mode says the one in
// force.
type MacroTargets struct {
	// Mode is ModeFixed, ModeRatios, or another of Cronometer's ways,
	// which this client reads and does not set.
	Mode string
	// The targets in grams, of ModeFixed; nil for one not set.
	Protein  *float64
	Fat      *float64
	NetCarbs *float64
	// The shares of the day's energy, of ModeRatios, in hundredths: 30 is
	// thirty per cent. Nil when the account has none, or none that add up.
	ProteinShare *float64
	CarbsShare   *float64
	FatShare     *float64
	// WeightGoal is the weight the account aims to gain a week, or to lose
	// when negative, in WeightUnit; Cronometer works the day's energy out
	// from it. Nil when not set.
	WeightGoal *float64
	WeightUnit string
}

// FixedTargets is targets to set. A nil field is kept as it is.
type FixedTargets struct {
	// Grams a day. They are of ModeFixed: an account in another mode is
	// refused them.
	Protein  *float64
	Fat      *float64
	NetCarbs *float64
	// WeightGoal is the weight to gain a week, or to lose when negative, in
	// the account's unit.
	WeightGoal *float64
	// Milligrams of sodium a day, the least and the most.
	SodiumMin *float64
	SodiumMax *float64
}

// targetAnswer is a target on the wire.
type targetAnswer struct {
	ID      int64    `json:"id"`
	Min     *float64 `json:"min"`
	Max     *float64 `json:"max"`
	Visible *bool    `json:"vis"`
	Custom  bool     `json:"custom"`
}

// rows is the account's targets as Cronometer has them, in its order.
func (c *Client) rows(ctx context.Context) ([]targetAnswer, error) {
	var answer struct {
		Targets []targetAnswer `json:"targets"`
	}

	err := c.ask(ctx, "/api/v2/get_targets", nil, &answer)
	if err != nil {
		return nil, err
	}

	return answer.Targets, nil
}

// byNutrient is the account's targets as Cronometer has them, by nutrient.
func (c *Client) byNutrient(ctx context.Context) (map[int64]targetAnswer, error) {
	rows, err := c.rows(ctx)
	if err != nil {
		return nil, err
	}

	byNutrient := make(map[int64]targetAnswer, len(rows))
	for _, row := range rows {
		byNutrient[row.ID] = row
	}

	return byNutrient, nil
}

// Targets is what the account aims at of each nutrient it has a target
// for, in the order Cronometer gives them.
func (c *Client) Targets(ctx context.Context) ([]Target, error) {
	rows, err := c.rows(ctx)
	if err != nil {
		return nil, err
	}

	targets := make([]Target, 0, len(rows))
	for _, row := range rows {
		targets = append(targets, Target{NutrientID: row.ID, Min: row.Min, Max: row.Max, Custom: row.Custom})
	}

	return targets, nil
}

// MacroTargets is how the account sets its targets of protein,
// carbohydrates and fat.
func (c *Client) MacroTargets(ctx context.Context) (MacroTargets, error) {
	prefs, err := c.prefs(ctx)
	if err != nil {
		return MacroTargets{}, err
	}

	return macroTargets(prefs), nil
}

// macroTargets reads the targets out of an account's preferences.
func macroTargets(prefs map[string]string) MacroTargets {
	read := MacroTargets{
		Mode:    prefs[prefMode],
		Protein: setting(prefs, prefProtein), Fat: setting(prefs, prefFat), NetCarbs: setting(prefs, prefNetCarbs),
		WeightGoal: setting(prefs, prefWeightGoal), WeightUnit: prefs[prefWeightUnit],
	}

	// The preferences hold ratios, which need not add up to a hundred.
	protein, carbs, fat := setting(prefs, prefShareOfP), setting(prefs, prefShareOfC), setting(prefs, prefShareOfF)
	if protein == nil || carbs == nil || fat == nil || *protein < 0 || *carbs < 0 || *fat < 0 {
		return read
	}

	total := *protein + *carbs + *fat
	if total <= 0 || math.IsInf(total, 1) {
		return read
	}

	share := func(part float64) *float64 {
		of := part / total * allOfIt

		return &of
	}

	read.ProteinShare, read.CarbsShare, read.FatShare = share(*protein), share(*carbs), share(*fat)

	return read
}

// setting is a preference that is a number; nil for one not set, or that
// is none.
func setting(prefs map[string]string, key string) *float64 {
	text, set := prefs[key]
	if !set {
		return nil
	}

	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}

	return &value
}

// pointed writes a number as the application writes a preference: with a
// point, 30.0 for thirty.
func pointed(value float64) string {
	text := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}

	return text
}

// setPref sets one preference of the account.
func (c *Client) setPref(ctx context.Context, key, value string) error {
	var said verdict

	err := c.call(ctx, "/api/v2/set_pref", firstRevision, map[string]any{"key": key, "val": value}, &said)
	if err != nil {
		return err
	}

	if said.Result != resultDone {
		return unansweredf("the preference %s was answered %q", key, said.Result)
	}

	return nil
}

// valid is whether the targets can be set.
func (f FixedTargets) valid() error {
	within := func(what string, value *float64, least, most float64) error {
		if value != nil && !(*value >= least && *value <= most) {
			return fmt.Errorf("%w: %s of %v, which is not from %v to %v", ErrArgument, what, *value, least, most)
		}

		return nil
	}

	for _, err := range []error{
		within("protein", f.Protein, 0, mostGrams), within("fat", f.Fat, 0, mostGrams),
		within("net carbohydrates", f.NetCarbs, 0, mostGrams),
		within("a weight a week", f.WeightGoal, -mostGoal, mostGoal),
		within("sodium", f.SodiumMin, 0, mostSodium), within("sodium", f.SodiumMax, 0, mostSodium),
	} {
		if err != nil {
			return err
		}
	}

	if f == (FixedTargets{}) {
		return fmt.Errorf("%w: no target to set", ErrArgument)
	}

	return nil
}

// SetTargets sets targets of the account. A target in grams is kept in two
// places, which the application shows one beside the day's totals and the
// other in its summary: both are written, and both are read back, since a
// target that did not take is ErrAnswer. Targets in grams are of ModeFixed:
// an account in another mode is ErrRefused, and nothing is changed. What is
// refused is refused before anything is written; a write that fails after
// others were made leaves the account between what it had and what was
// asked, and the error says so.
func (c *Client) SetTargets(ctx context.Context, targets FixedTargets) error {
	if err := targets.valid(); err != nil {
		return err
	}

	done, err := c.edit(ctx)
	if err != nil {
		return err
	}

	defer done()

	prefs, rows := targets.writes()

	if len(rows) != 0 {
		var account map[string]string

		if account, err = c.prefs(ctx); err != nil {
			return err
		}

		if account[prefMode] != ModeFixed {
			return fmt.Errorf("%w: targets in grams are for an account that sets its targets in grams; "+
				"this one does not, and is to be switched to fixed targets in Cronometer", ErrRefused)
		}
	}

	current, err := c.sodium(ctx, rows, targets.SodiumMin, targets.SodiumMax)
	if err != nil {
		return err
	}

	wrote := 0

	// The preferences, then the rows: the application shows the rows, and
	// they are not written over preferences that did not take.
	if err = c.setPrefs(ctx, prefs, &wrote); err == nil {
		err = c.setRows(ctx, current, rows, &wrote)
	}

	if err != nil && wrote > 0 {
		return fmt.Errorf("%w; %d of the %d writes of these targets were made before it, "+
			"and the account is between what it had and what was asked", err, wrote, len(prefs)+len(rows))
	}

	return err
}

// writes is the preferences and the rows the targets are written as, but
// for sodium's, which wants what the account has of it.
func (f FixedTargets) writes() (map[string]string, map[int64][2]*float64) {
	prefs := map[string]string{}
	rows := map[int64][2]*float64{}

	for _, gram := range []struct {
		nutrient int64
		key      string
		value    *float64
	}{
		{NutrientProtein, prefProtein, f.Protein}, {NutrientFat, prefFat, f.Fat}, {netCarbs, prefNetCarbs, f.NetCarbs},
	} {
		if gram.value == nil {
			continue
		}

		tenths := strconv.FormatFloat(*gram.value, 'f', 1, 64)
		prefs[gram.key], prefs[gram.key+twin] = tenths, tenths
		rows[gram.nutrient] = [2]*float64{gram.value, gram.value}
	}

	if f.WeightGoal != nil {
		prefs[prefWeightGoal] = strconv.FormatFloat(*f.WeightGoal, 'f', 1, 64)
	}

	return prefs, rows
}

// sodium puts among the targets to set the one of sodium, of which one
// bound may be given and the other kept, and returns the targets the
// account has, when any is to be set.
func (c *Client) sodium(
	ctx context.Context,
	rows map[int64][2]*float64,
	least, most *float64,
) (map[int64]targetAnswer, error) {
	if len(rows) == 0 && least == nil && most == nil {
		return map[int64]targetAnswer{}, nil
	}

	current, err := c.byNutrient(ctx)
	if err != nil {
		return nil, err
	}

	if least == nil && most == nil {
		return current, nil
	}

	if least == nil {
		least = current[NutrientSodium].Min
	}

	if most == nil {
		most = current[NutrientSodium].Max
	}

	if least != nil && most != nil && *least > *most {
		return nil, fmt.Errorf("%w: the least sodium, %v, would be over the most, %v", ErrArgument, *least, *most)
	}

	rows[NutrientSodium] = [2]*float64{least, most}

	return current, nil
}

// setPrefs sets preferences, in the order of their names, and reads them
// back; wrote counts those it set.
func (c *Client) setPrefs(ctx context.Context, prefs map[string]string, wrote *int) error {
	if len(prefs) == 0 {
		return nil
	}

	for _, key := range slices.Sorted(maps.Keys(prefs)) {
		if err := c.setPref(ctx, key, prefs[key]); err != nil {
			return err
		}

		*wrote++
	}

	kept, err := c.prefs(ctx)
	if err != nil {
		return err
	}

	for key, value := range prefs {
		if !sameNumber(kept[key], value) {
			return fmt.Errorf("%w: the preference %s was set to %s and reads %q", ErrAnswer, key, value, kept[key])
		}
	}

	return nil
}

// sameNumber is whether two preferences are the same number, however each
// is written, 150 or 150.0; what is no number is the same as itself alone.
func sameNumber(one, other string) bool {
	first, firstErr := strconv.ParseFloat(one, 64)
	second, secondErr := strconv.ParseFloat(other, 64)

	if firstErr != nil || secondErr != nil {
		return one == other
	}

	return first == second
}

// setRows sets the targets Cronometer keeps by nutrient, in the order of
// their ids, and reads them back; wrote counts those it set. A target is
// sent whole: a field left out is cleared, so what the account has of it
// goes back with what changed.
func (c *Client) setRows(
	ctx context.Context,
	current map[int64]targetAnswer,
	rows map[int64][2]*float64,
	wrote *int,
) error {
	if len(rows) == 0 {
		return nil
	}

	for _, nutrient := range slices.Sorted(maps.Keys(rows)) {
		visible := true
		if shown := current[nutrient].Visible; shown != nil {
			visible = *shown
		}

		var said verdict

		err := c.call(ctx, "/api/v2/edit_target", firstRevision, map[string]any{
			"id": nutrient, "min": rows[nutrient][0], "max": rows[nutrient][1], "vis": visible,
			// The target's custom, by the name the route takes it under.
			"cus": true,
		}, &said)
		if err != nil {
			return err
		}

		if said.Result != resultDone {
			return unansweredf("the target of nutrient %d was answered %q", nutrient, said.Result)
		}

		*wrote++
	}

	kept, err := c.byNutrient(ctx)
	if err != nil {
		return err
	}

	for nutrient, bounds := range rows {
		if !same(kept[nutrient].Min, bounds[0]) || !same(kept[nutrient].Max, bounds[1]) {
			return fmt.Errorf("%w: the target of nutrient %d did not take", ErrAnswer, nutrient)
		}
	}

	return nil
}

// same is whether two bounds are the same: both not set, or both the same
// number.
func same(one, other *float64) bool {
	if one == nil || other == nil {
		return one == other
	}

	return *one == *other
}

// SetShares sets the shares of the day's energy the account aims to take
// from protein, carbohydrates and fat, in hundredths that add up to a
// hundred. They are of ModeRatios: an account in another mode is
// ErrRefused, and nothing is changed. The three are set one after another
// and read back: one that did not take is ErrAnswer. When one fails, it and
// those set before it are set back to what they were, and the error says
// what the account then has. It is ErrUnconfirmed when that could not be
// read, and only then. A first share that was not sent changes nothing, and
// is that failure alone.
func (c *Client) SetShares(ctx context.Context, protein, carbs, fat float64) error {
	if err := apportioned(protein, carbs, fat); err != nil {
		return err
	}

	done, err := c.edit(ctx)
	if err != nil {
		return err
	}

	defer done()

	before, err := c.prefs(ctx)
	if err != nil {
		return err
	}

	if before[prefMode] != ModeRatios {
		return fmt.Errorf("%w: shares of energy are for an account that sets its targets as ratios; "+
			"this one does not, and is to be switched to macro ratios in Cronometer", ErrRefused)
	}

	keys := []string{prefShareOfP, prefShareOfC, prefShareOfF}
	shares := []float64{protein, carbs, fat}

	for index, share := range shares {
		err = c.setPref(ctx, keys[index], pointed(share))
		if err == nil {
			continue
		}

		// Nothing was sent, and nothing before it: there is nothing to put
		// back, and nothing to read.
		if index == 0 && unsent(err) {
			return err
		}

		// The one that failed may have taken all the same: it is put back
		// with those before it.
		state, read := c.restore(ctx, before, keys[:index+1])

		return fmt.Errorf("%w; %s", settled(err, read), state)
	}

	kept, err := c.prefs(ctx)
	if err != nil {
		return err
	}

	for index, share := range shares {
		if !sameNumber(kept[keys[index]], pointed(share)) {
			return fmt.Errorf("%w: the preference %s was set to %s and reads %q",
				ErrAnswer, keys[index], pointed(share), kept[keys[index]])
		}
	}

	return nil
}

// apportioned is whether three shares can be set: each from 0 to 100, and
// the three a hundred.
func apportioned(protein, carbs, fat float64) error {
	for _, share := range []float64{protein, carbs, fat} {
		if !(share >= 0 && share <= allOfIt) {
			return fmt.Errorf("%w: a share of %v, which is not from 0 to 100", ErrArgument, share)
		}
	}

	if total := protein + carbs + fat; math.Abs(total-allOfIt) > near {
		return fmt.Errorf("%w: shares that add up to %v, not to 100", ErrArgument, total)
	}

	return nil
}

// restore sets preferences back to what they were, those that had a value,
// and says what the account then has of the three shares, from the account
// and not from how the setting back went, and whether the account was read.
func (c *Client) restore(ctx context.Context, before map[string]string, keys []string) (string, bool) {
	for _, key := range keys {
		if was, set := before[key]; set {
			// Whether it took is read below.
			_ = c.setPref(ctx, key, was)
		}
	}

	now, err := c.prefs(ctx)
	if err != nil {
		return "what the shares now are could not be read", false
	}

	for _, key := range []string{prefShareOfP, prefShareOfC, prefShareOfF} {
		was, had := before[key]
		is, has := now[key]

		if had != has || !sameNumber(was, is) {
			return fmt.Sprintf("the shares were left changed in part: protein %q, carbohydrates %q, fat %q",
				now[prefShareOfP], now[prefShareOfC], now[prefShareOfF]), true
		}
	}

	return "the shares are as they were", true
}

// The schedules and the templates of an account's targets are given as
// Cronometer gives them: their shape is not known here.

// MacroSchedules is which of the account's templates of targets is in
// force on each day of the week, as Cronometer gives it.
func (c *Client) MacroSchedules(ctx context.Context) (json.RawMessage, error) {
	return c.raw(ctx, "/api/v2/get_macro_schedules", nil)
}

// MacroTemplates is the account's templates of targets, as Cronometer gives
// them.
func (c *Client) MacroTemplates(ctx context.Context) (json.RawMessage, error) {
	return c.raw(ctx, "/api/v2/get_macro_target_templates", nil)
}

// raw is an answer as it came, for a route that reads the account and
// whose answer this client does not read into.
func (c *Client) raw(ctx context.Context, route string, payload map[string]any) (json.RawMessage, error) {
	var answer json.RawMessage

	if err := c.ask(ctx, route, payload, &answer); err != nil {
		return nil, err
	}

	return answer, nil
}
