package cronometer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// The kinds of a diary entry.
const (
	// KindServing is an amount of a food.
	KindServing = "Serving"
	// KindExercise is an exercise.
	KindExercise = "Exercise"
	// KindNote is a note.
	KindNote = "Note"
	// KindBiometric is a reading of a biometric.
	KindBiometric = "Biometric"
)

const (
	// groupShift is where an entry's order holds its group: above the bits
	// that order it within the group.
	groupShift = 16
	orderMask  = 1<<groupShift - 1
	// percent is the weight a food's nutrients are given for, in grams.
	percent = 100
)

// The nutrients a diary entry is summed up by, by their ids in every
// account's catalogue.
const (
	nutrientEnergy  = 208
	nutrientProtein = 203
	nutrientCarbs   = 205
	nutrientFat     = 204
)

// groupDefaults is the groups of an account that never named its own, as
// the application shows them: a name, and whether the group is shown.
//
//nolint:gochecknoglobals // a table that nothing writes
var groupDefaults = [...]Group{
	{Number: 0, Name: "Uncategorized", Enabled: true},
	{Number: 1, Name: "Breakfast", Enabled: true},
	{Number: 2, Name: "Lunch", Enabled: true},
	{Number: 3, Name: "Dinner", Enabled: true},
	{Number: 4, Name: "Snacks", Enabled: true},
	{Number: 5, Name: "Group 6"},
	{Number: 6, Name: "Group 7"},
	{Number: 7, Name: "Group 8"},
}

// Group is one of the account's diary groups, the meals a day is cut into.
// Their names are the account's own: Lunch is not the same number in every
// account.
type Group struct {
	Number int
	Name   string
	// Enabled is whether the account shows the group.
	Enabled bool
}

// Macros is what an entry holds of energy, in kilocalories, and of
// protein, carbohydrates and fat, in grams.
type Macros struct {
	Energy  float64
	Protein float64
	Carbs   float64
	Fat     float64
}

// Ref names one entry of a day's diary: its kind, and its id among the
// entries of that kind. Two entries of different kinds may have the same id.
type Ref struct {
	Kind string
	ID   string
}

// Entry is one line of a day's diary.
type Entry struct {
	// ID names the entry among those of its Kind. Empty for an entry of a
	// kind this client does not know.
	ID   string
	Kind string
	// Name is the food's name for a serving, the entry's own otherwise.
	// Empty for a serving whose food Cronometer did not return.
	Name string
	// Group is the number of the group the entry sits in.
	Group int

	// A serving's.
	FoodID    int64
	MeasureID int64
	// Measure is the name of the serving's measure; empty when the food
	// has no such measure.
	Measure string
	// Amount is how much was eaten: grams, or servings when Servings.
	Amount   float64
	Servings bool
	// Macros is nil for a serving whose food Cronometer did not return.
	Macros *Macros

	// A note's.
	Text string

	// An exercise's: the activity, how long it lasted, and the energy it
	// burned, in kilocalories.
	ActivityID int64
	Minutes    float64
	Burned     float64

	// A biometric's: what was measured, the reading, and the unit it is
	// in, whose name is empty when Cronometer has no such unit.
	MetricID int64
	UnitID   int64
	Unit     string
	Value    float64
}

// Ref is the entry's name, to Remove it by.
func (e Entry) Ref() Ref { return Ref{Kind: e.Kind, ID: e.ID} }

// Energy is a day's energy, in kilocalories.
type Energy struct {
	// Target is what the account aims at for the day, as Cronometer
	// computes it from the account's settings and the day's exercise.
	Target   float64
	Consumed float64
}

// Diary is a day of an account's diary.
type Diary struct {
	Day     Day
	Groups  []Group
	Entries []Entry
	// Energy is nil when Cronometer gave no summary for the day.
	Energy *Energy
}

// Serving is an amount of a food to log.
type Serving struct {
	Day  Day
	Time Clock
	// Group is the number of one of the account's groups.
	Group     int
	FoodID    int64
	MeasureID int64
	// Amount is in grams, or in servings under a measure that counts
	// servings.
	Amount float64
}

// Change is what to change of a logged serving. A nil field is kept as it
// is.
type Change struct {
	Amount    *float64
	MeasureID *int64
	// Group moves the serving to the end of that group.
	Group *int
}

// entryAnswer is what this client reads of a diary entry on the wire. An
// entry is sent back to the API whole, as it came, so the rest of it is
// kept beside.
type entryAnswer struct {
	Type        string      `json:"type"`
	ServingID   json.Number `json:"servingId"`
	ExerciseID  json.Number `json:"exerciseId"`
	NoteID      json.Number `json:"noteId"`
	BiometricID json.Number `json:"biometricId"`
	Name        string      `json:"name"`
	Order       int64       `json:"order"`
	FoodID      int64       `json:"foodId"`
	MeasureID   int64       `json:"measureId"`
	Grams       float64     `json:"grams"`
	Text        string      `json:"text"`
	ActivityID  int64       `json:"activityId"`
	Minutes     float64     `json:"minutes"`
	Calories    float64     `json:"calories"`
	MetricID    int64       `json:"metricId"`
	UnitID      int64       `json:"unitId"`
	Amount      float64     `json:"amount"`

	whole json.RawMessage
}

// idField is the field an entry of each kind has its id in.
func idField(kind string) string {
	switch kind {
	case KindServing:
		return "servingId"
	case KindExercise:
		return "exerciseId"
	case KindNote:
		return "noteId"
	case KindBiometric:
		return "biometricId"
	}

	return ""
}

// id is the entry's id among those of its kind; empty for a kind this
// client does not know.
func (e *entryAnswer) id() string {
	switch e.Type {
	case KindServing:
		return e.ServingID.String()
	case KindExercise:
		return e.ExerciseID.String()
	case KindNote:
		return e.NoteID.String()
	case KindBiometric:
		return e.BiometricID.String()
	}

	return ""
}

// targetsAnswer is the part of a day's summary that has its energy target.
type targetsAnswer struct {
	Energy *float64 `json:"energy"`
}

// consumedAnswer is the part of a day's summary that has its energy
// consumed.
type consumedAnswer struct {
	Total *float64 `json:"total"`
}

// summaryAnswer is a day's summary on the wire.
type summaryAnswer struct {
	Macros   targetsAnswer  `json:"macros"`
	Consumed consumedAnswer `json:"consumed"`
}

// idAnswer is an answer that names the serving it is about.
type idAnswer struct {
	ID json.Number `json:"id"`
}

// diaryAnswer is a day's diary on the wire.
type diaryAnswer struct {
	Diary   []json.RawMessage `json:"diary"`
	Summary summaryAnswer     `json:"summary"`

	entries []entryAnswer
}

// read is the day's diary as Cronometer has it.
func (c *Client) read(ctx context.Context, day Day) (*diaryAnswer, error) {
	if day.IsZero() {
		return nil, fmt.Errorf("%w: no day", ErrArgument)
	}

	var answer diaryAnswer

	err := c.call(ctx, "/api/v2/get_diary", firstRevision, map[string]any{"day": day.wire()}, &answer)
	if err != nil {
		return nil, err
	}

	for _, whole := range answer.Diary {
		entry := entryAnswer{whole: whole}

		if err = json.Unmarshal(whole, &entry); err != nil {
			return nil, fmt.Errorf("%w: an entry of the diary of %s: %w", ErrAnswer, day, err)
		}

		answer.entries = append(answer.entries, entry)
	}

	return &answer, nil
}

// find is the entry of that name in the diary.
func (d *diaryAnswer) find(ref Ref) (entryAnswer, bool) {
	for _, entry := range d.entries {
		if ref.ID != "" && entry.Type == ref.Kind && entry.id() == ref.ID {
			return entry, true
		}
	}

	return entryAnswer{}, false
}

// serving is the serving of that id in the diary.
func (d *diaryAnswer) serving(id string) (entryAnswer, bool) {
	return d.find(Ref{Kind: KindServing, ID: id})
}

// Diary is a day of the account's diary: its entries in Cronometer's order,
// each serving with its food's name and what it holds, and the account's
// groups to read the entries' group numbers by.
func (c *Client) Diary(ctx context.Context, day Day) (Diary, error) {
	answer, err := c.read(ctx, day)
	if err != nil {
		return Diary{}, err
	}

	var ids []int64

	for _, entry := range answer.entries {
		if entry.Type == KindServing && !slices.Contains(ids, entry.FoodID) {
			ids = append(ids, entry.FoodID)
		}
	}

	foods, err := c.foods(ctx, ids)
	if err != nil {
		return Diary{}, err
	}

	groups, err := c.Groups(ctx)
	if err != nil {
		return Diary{}, err
	}

	diary := Diary{Day: day, Groups: groups, Entries: make([]Entry, 0, len(answer.entries))}

	for _, entry := range answer.entries {
		diary.Entries = append(diary.Entries, entry.entry(foods))
	}

	if err = c.nameExercises(ctx, diary.Entries); err != nil {
		return Diary{}, err
	}

	if err = c.nameBiometrics(ctx, diary.Entries); err != nil {
		return Diary{}, err
	}

	if target, consumed := answer.Summary.Macros.Energy, answer.Summary.Consumed.Total; target != nil &&
		consumed != nil {
		diary.Energy = &Energy{Target: *target, Consumed: *consumed}
	}

	return diary, nil
}

// entry is a diary entry as the package gives it.
func (e *entryAnswer) entry(foods map[int64]Food) Entry {
	entry := Entry{ID: e.id(), Kind: e.Type, Name: e.Name, Group: int(e.Order >> groupShift)}

	switch e.Type {
	case KindNote:
		entry.Text = e.Text
	case KindExercise:
		// An exercise's energy is written as what it takes away.
		entry.ActivityID, entry.Minutes, entry.Burned = e.ActivityID, e.Minutes, math.Abs(e.Calories)
	case KindBiometric:
		entry.MetricID, entry.UnitID, entry.Value = e.MetricID, e.UnitID, e.Amount
	}

	if e.Type != KindServing {
		return entry
	}

	entry.FoodID, entry.MeasureID, entry.Amount = e.FoodID, e.MeasureID, e.Grams

	food, ok := foods[e.FoodID]
	if !ok {
		return entry
	}

	entry.Name = food.Name

	// The entry's measure says what its amount counts; an entry whose
	// measure the food no longer has is read by the food's default one.
	measure, ok := food.measure(e.MeasureID)
	if ok {
		entry.Measure = measure.Name
	} else {
		measure, _ = food.measure(food.DefaultMeasureID)
	}

	entry.Servings = measure.Servings

	scale := e.Grams / percent
	if measure.Servings {
		scale = e.Grams
	}

	entry.Macros = &Macros{}

	for _, content := range food.Nutrients {
		switch content.ID {
		case nutrientEnergy:
			entry.Macros.Energy = content.Amount * scale
		case nutrientProtein:
			entry.Macros.Protein = content.Amount * scale
		case nutrientCarbs:
			entry.Macros.Carbs = content.Amount * scale
		case nutrientFat:
			entry.Macros.Fat = content.Amount * scale
		}
	}

	return entry
}

// prefs is the account's preferences, each as it is written: a string as
// its text, anything else, a number, a bare true, as its JSON.
func (c *Client) prefs(ctx context.Context) (map[string]string, error) {
	var answer struct {
		Prefs []map[string]json.RawMessage `json:"prefs"`
	}

	err := c.call(ctx, "/api/v2/get_profile", firstRevision, nil, &answer)
	if err != nil {
		return nil, err
	}

	prefs := map[string]string{}

	for _, pref := range answer.Prefs {
		for key, raw := range pref {
			var text string
			if json.Unmarshal(raw, &text) != nil {
				text = string(raw)
			}

			prefs[key] = text
		}
	}

	return prefs, nil
}

// Groups is the account's eight diary groups, in the diary's order. A
// group the account never named or never switched has the application's
// default for it.
func (c *Client) Groups(ctx context.Context) ([]Group, error) {
	prefs, err := c.prefs(ctx)
	if err != nil {
		return nil, err
	}

	groups := slices.Clone(groupDefaults[:])

	for i := range groups {
		key := fmt.Sprintf("DG%02d", i+1)

		if name := prefs[key]; name != "" {
			groups[i].Name = name
		}

		if shown, ok := prefs[key+"ON"]; ok {
			groups[i].Enabled = strings.EqualFold(shown, "true")
		}
	}

	return groups, nil
}

// Add logs a serving and returns its id. The group, the food and the
// measure are Cronometer's to refuse: only what cannot be sent is refused
// here.
func (c *Client) Add(ctx context.Context, serving Serving) (string, error) {
	switch {
	case serving.Day.IsZero():
		return "", fmt.Errorf("%w: no day", ErrArgument)
	case serving.Group < 0 || serving.Group >= len(groupDefaults):
		return "", fmt.Errorf("%w: no group %d", ErrArgument, serving.Group)
	case !positive(serving.Amount):
		return "", fmt.Errorf("%w: an amount of %v", ErrArgument, serving.Amount)
	}

	current, _, err := c.session(ctx, "")
	if err != nil {
		return "", err
	}

	var answer idAnswer

	err = c.call(ctx, "/api/v2/add_serving", entryRevision, map[string]any{
		"serving": map[string]any{
			"order":         serving.Group<<groupShift | 1,
			"day":           serving.Day.wire(),
			"time":          serving.Time.wire(),
			"offset":        nil,
			"source":        nil,
			"userId":        current.user,
			"servingId":     nil,
			"type":          KindServing,
			"foodId":        serving.FoodID,
			"measureId":     serving.MeasureID,
			"grams":         serving.Amount,
			"translationId": 0,
		},
	}, &answer)
	if err != nil {
		return "", err
	}

	if answer.ID.String() == "" {
		return "", fmt.Errorf("%w: no id for the serving added on %s", ErrAnswer, serving.Day)
	}

	return answer.ID.String(), nil
}

// Change changes a serving logged on that day. The serving is read from
// the diary and sent back whole with what changed, as the application does.
func (c *Client) Change(ctx context.Context, day Day, servingID string, change Change) error {
	if err := change.valid(); err != nil {
		return err
	}

	diary, err := c.read(ctx, day)
	if err != nil {
		return err
	}

	found, ok := diary.serving(servingID)
	if !ok {
		return fmt.Errorf("%w: no serving %q on %s", ErrArgument, servingID, day)
	}

	serving, err := found.object()
	if err != nil {
		return err
	}

	if change.Amount != nil {
		serving["grams"] = *change.Amount
	}

	if change.MeasureID != nil {
		serving["measureId"] = *change.MeasureID
	}

	if change.Group != nil && int(found.Order>>groupShift) != *change.Group {
		serving["order"] = diary.end(*change.Group)
	}

	var answer idAnswer

	err = c.call(ctx, "/api/v2/edit_serving", entryRevision, map[string]any{"serving": serving}, &answer)
	if err != nil {
		return err
	}

	if answer.ID.String() != servingID {
		return fmt.Errorf("%w: the change of serving %s answered %q", ErrAnswer, servingID, answer.ID.String())
	}

	return nil
}

// valid is whether the change can be sent.
func (c Change) valid() error {
	switch {
	case c == Change{}:
		return fmt.Errorf("%w: nothing to change", ErrArgument)
	case c.Amount != nil && !positive(*c.Amount):
		return fmt.Errorf("%w: an amount of %v", ErrArgument, *c.Amount)
	case c.Group != nil && (*c.Group < 0 || *c.Group >= len(groupDefaults)):
		return fmt.Errorf("%w: no group %d", ErrArgument, *c.Group)
	}

	return nil
}

// end is the order that puts an entry after the last of a group.
func (d *diaryAnswer) end(group int) int64 {
	var last int64

	for _, entry := range d.entries {
		if int(entry.Order>>groupShift) == group {
			last = max(last, entry.Order&orderMask)
		}
	}

	return int64(group)<<groupShift | (last + 1)
}

// Complete marks a day of the diary as complete, or as not.
func (c *Client) Complete(ctx context.Context, day Day, complete bool) error {
	if day.IsZero() {
		return fmt.Errorf("%w: no day", ErrArgument)
	}

	return c.call(ctx, "/api/v2/set_complete", firstRevision, map[string]any{
		"day":      day.wire(),
		"complete": complete,
	}, nil)
}

// Copy adds to a day the entries of another. What the day already has
// stays: a copy made twice is there twice.
func (c *Client) Copy(ctx context.Context, from, onto Day) error {
	switch {
	case from.IsZero() || onto.IsZero():
		return fmt.Errorf("%w: no day", ErrArgument)
	case from == onto:
		return fmt.Errorf("%w: %s copied onto itself", ErrArgument, from)
	}

	return c.call(ctx, "/api/v2/copy", firstRevision, map[string]any{
		"from": from.wire(),
		"to":   onto.wire(),
		// Every group of the day, not one.
		"diaryGroupNumber": nil,
	}, nil)
}

// Remove removes entries of that day, of any kind, all of them or none: a
// name that is no entry of the day is ErrArgument, and nothing is removed.
func (c *Client) Remove(ctx context.Context, day Day, refs ...Ref) error {
	if len(refs) == 0 {
		return fmt.Errorf("%w: no entry to remove", ErrArgument)
	}

	diary, err := c.read(ctx, day)
	if err != nil {
		return err
	}

	entries := make([]map[string]any, 0, len(refs))

	for _, ref := range refs {
		found, ok := diary.find(ref)
		if !ok {
			return fmt.Errorf("%w: no %s %q on %s", ErrArgument, kindName(ref.Kind), ref.ID, day)
		}

		var entry map[string]any

		if entry, err = found.removal(); err != nil {
			return err
		}

		entries = append(entries, entry)
	}

	if err = c.destroy(ctx, "/diary-entries", map[string]any{"diaryEntries": entries}); err != nil {
		return err
	}

	// The route has answered a success and removed nothing
	// (docs/design.md), so the diary says whether it did.
	if diary, err = c.read(ctx, day); err != nil {
		return err
	}

	for _, ref := range refs {
		if _, still := diary.find(ref); still {
			return fmt.Errorf("%w: the removal was answered and %s %s is still on %s",
				ErrAnswer, kindName(ref.Kind), ref.ID, day)
		}
	}

	return nil
}

// kindName is a kind as a sentence says it.
func kindName(kind string) string {
	if kind == "" {
		return "entry"
	}

	return strings.ToLower(kind)
}

// removal is the entry as the removal takes it: whole, a note's or a
// biometric's id under the name id, and its meta as that object's text.
func (e *entryAnswer) removal() (map[string]any, error) {
	entry, err := e.object()
	if err != nil {
		return nil, err
	}

	if e.Type == KindNote || e.Type == KindBiometric {
		entry["id"] = entry[idField(e.Type)]
		delete(entry, idField(e.Type))
	}

	if meta, isObject := entry["meta"].(map[string]any); isObject {
		text, _ := json.Marshal(meta)
		entry["meta"] = string(text)
	}

	return entry, nil
}

// object is the entry whole, to send back. Its numbers are kept as they
// are written: an id is longer than a float64 holds exactly.
func (e *entryAnswer) object() (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(e.whole))
	decoder.UseNumber()

	var whole map[string]any

	if err := decoder.Decode(&whole); err != nil {
		return nil, fmt.Errorf("%w: %s %s: %w", ErrAnswer, kindName(e.Type), e.id(), err)
	}

	if whole == nil {
		return nil, fmt.Errorf("%w: %s %s is no object", ErrAnswer, kindName(e.Type), e.id())
	}

	return whole, nil
}

// countable is whether a reading can be recorded: nothing, or more. One
// with no end is refused where the body is written: JSON has no such
// number.
func countable(value float64) bool { return value >= 0 }

// positive is whether an amount can be logged.
func positive(amount float64) bool {
	return amount > 0 && !math.IsInf(amount, 1)
}
