package cronometer

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
)

const (
	// kilogramsPerPound is what the account's weight, kept in kilograms, is
	// sent in pounds by.
	kilogramsPerPound = 0.45359237
	// tenth is the precision the weight is sent to.
	tenth = 10
)

// Activity is something an exercise can be logged as.
type Activity struct {
	ID   int64
	Name string
	// Legacy is whether the activity is of the older of Cronometer's two
	// catalogues, the more detailed one: "Walking 3.0 mph, moderate".
	Legacy bool
}

// Exercise is an exercise to log.
type Exercise struct {
	Day Day
	// Group is the number of one of the account's groups.
	Group int
	// ActivityID is one of Activities.
	ActivityID int64
	Minutes    float64
	// Burned is the energy the exercise took, in kilocalories. Cronometer
	// is not asked to work it out.
	Burned float64
}

// activityAnswer is an activity on the wire.
type activityAnswer struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Activities is every activity an exercise can be logged as, read once for
// the Client: Cronometer's current catalogue, by id, then its older one.
func (c *Client) Activities(ctx context.Context) ([]Activity, error) {
	held := c.held()

	held.mu.Lock()
	known := held.activities
	held.mu.Unlock()

	if known != nil {
		return slices.Clone(known), nil
	}

	var current struct {
		Activities map[string]activityAnswer `json:"activitiesMap"`
	}

	err := c.call(ctx, "/api/v2/get_activity_forest", firstRevision, nil, &current)
	if err != nil {
		return nil, err
	}

	var older struct {
		Activities []activityAnswer `json:"activities"`
	}

	err = c.call(ctx, "/api/v2/all_legacy_activities", firstRevision, nil, &older)
	if err != nil {
		return nil, err
	}

	known = make([]Activity, 0, len(current.Activities)+len(older.Activities))

	for _, given := range current.Activities {
		known = append(known, Activity{ID: given.ID, Name: given.Name})
	}

	slices.SortFunc(known, func(a, b Activity) int { return cmp.Compare(a.ID, b.ID) })

	for _, given := range older.Activities {
		known = append(known, Activity{ID: given.ID, Name: given.Name, Legacy: true})
	}

	held.mu.Lock()
	held.activities = known
	held.mu.Unlock()

	return slices.Clone(known), nil
}

// nameExercises gives the exercises among entries that came with no name
// their activity's.
func (c *Client) nameExercises(ctx context.Context, entries []Entry) error {
	var names map[int64]string

	for i, entry := range entries {
		if entry.Kind != KindExercise || entry.Name != "" {
			continue
		}

		if names == nil {
			activities, err := c.Activities(ctx)
			if err != nil {
				return err
			}

			names = make(map[int64]string, len(activities))
			for _, activity := range activities {
				names[activity.ID] = activity.Name
			}
		}

		entries[i].Name = names[entry.ActivityID]
	}

	return nil
}

// AddExercise logs an exercise and returns its id. Cronometer takes an
// exercise with the weight of who did it, which is the account's: an
// account that has none is ErrRefused, and is to be given one in Cronometer.
func (c *Client) AddExercise(ctx context.Context, exercise Exercise) (string, error) {
	switch {
	case exercise.Day.IsZero():
		return "", fmt.Errorf("%w: no day", ErrArgument)
	case exercise.Group < 0 || exercise.Group >= len(groupDefaults):
		return "", fmt.Errorf("%w: no group %d", ErrArgument, exercise.Group)
	case !positive(exercise.Minutes):
		return "", fmt.Errorf("%w: an exercise of %v minutes", ErrArgument, exercise.Minutes)
	case exercise.Burned != 0 && !positive(exercise.Burned):
		return "", fmt.Errorf("%w: an exercise that burned %v kcal", ErrArgument, exercise.Burned)
	}

	prefs, err := c.prefs(ctx)
	if err != nil {
		return "", err
	}

	kilograms, err := strconv.ParseFloat(prefs["weightInKG"], 64)
	if err != nil || !positive(kilograms) {
		return "", fmt.Errorf("%w: the account has no weight; set one in Cronometer", ErrRefused)
	}

	current, _, err := c.session(ctx, "")
	if err != nil {
		return "", err
	}

	// An exercise's energy is written as what it takes away.
	calories := -exercise.Burned
	if exercise.Burned == 0 {
		calories = 0
	}

	var answer idAnswer

	err = c.call(ctx, "/api/v2/add_exercise", firstRevision, map[string]any{
		"exercise": map[string]any{
			"exerciseId":     nil,
			"type":           KindExercise,
			"activityId":     exercise.ActivityID,
			"activitySpecId": nil,
			"minutes":        exercise.Minutes,
			"calories":       calories,
			// The energy is the one given, not one for Cronometer to work
			// out from the activity.
			"calorieOverride": true,
			"weight":          math.Round(kilograms/kilogramsPerPound*tenth) / tenth,
			"day":             exercise.Day.wire(),
			"order":           exercise.Group<<groupShift | 1,
			"name":            nil,
			"meta":            nil,
			"externalId":      nil,
			"source":          nil,
			"userId":          current.user,
		},
	}, &answer)
	if err != nil {
		return "", err
	}

	if answer.ID.String() == "" {
		return "", fmt.Errorf("%w: no id for the exercise added on %s", ErrAnswer, exercise.Day)
	}

	return answer.ID.String(), nil
}
