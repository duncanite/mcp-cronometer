package cronometer_test

// An account's targets are kept in its preferences and, by nutrient, in
// rows of their own (docs/design.md, "The rules"). On top of the rules the
// package promises:
//
//   - a target in grams is written in both places, and both are read back:
//     one that did not take is ErrAnswer;
//   - what a call refuses, it refuses before it writes;
//   - targets in grams, and shares of energy, are refused to an account
//     that sets its targets another way;
//   - shares are put back as they were when one of the three fails.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// fixedAccount is the preferences and the targets of an account that sets
// its targets in grams.
func fixedAccount(api *cronometertest.API) {
	api.Prefs = map[string]any{
		"macroIndex": "0", "weightGoal": "-1.0", "weightUnit": "Pounds",
		"targets.fixed.protein": "151.0", "targets.fixed.protein.max": "151.0",
		"targets.fixed.fats": "143.0", "targets.fixed.fats.max": "143.0",
		"targets.fixed.net.carbs": "30.0", "targets.fixed.net.carbs.max": "30.0",
	}
	api.Targets = []cronometertest.Target{
		{ID: 203, Min: new(151.0), Max: new(151.0), Visible: true, Custom: true},
		{ID: 204, Min: new(143.0), Max: new(143.0), Custom: true},
		{ID: -1205, Min: new(30.0), Max: new(30.0), Visible: true, Custom: true},
		{ID: 307, Min: new(1500.0), Max: new(2300.0), Visible: true},
		{ID: 291, Min: new(25.0), Visible: true},
	}
}

// bounds is the least and the most of a nutrient's target, as the API
// keeps it.
func bounds(t *testing.T, api *cronometertest.API, nutrient int64) string {
	t.Helper()

	for _, target := range api.Targets {
		if target.ID != nutrient {
			continue
		}

		text := func(bound *float64) string {
			if bound == nil {
				return "none"
			}

			return fmt.Sprint(*bound)
		}

		return fmt.Sprintf(
			"%s to %s, shown %t, custom %t",
			text(target.Min),
			text(target.Max),
			target.Visible,
			target.Custom,
		)
	}

	t.Fatalf("no target of nutrient %d", nutrient)

	return ""
}

// said is what an error says; nothing for none.
func said(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// value is a number as text, and one not set as a dash.
func value(number *float64) string {
	if number == nil {
		return "-"
	}

	return fmt.Sprint(*number)
}

// TestMacroTargets: the way the account sets its targets, the grams and the
// weight goal as its preferences have them, and the ratios as shares of a
// hundred; ratios that are none are no shares.
func TestMacroTargets(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	fixedAccount(api)

	set, err := client.MacroTargets(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if set.Mode != cronometer.ModeFixed || value(set.Protein) != "151" || value(set.Fat) != "143" ||
		value(set.NetCarbs) != "30" || value(set.WeightGoal) != "-1" || set.WeightUnit != "Pounds" ||
		set.ProteinShare != nil || set.CarbsShare != nil || set.FatShare != nil {
		t.Fatalf("an account in grams: %+v", set)
	}

	for name, attempt := range map[string]struct {
		prefs map[string]any
		want  string
	}{
		"a hundred":      {map[string]any{"macroProtein": "30.0", "macroCarbs": "45.0", "macroLipids": "25.0"}, "30 45 25"},
		"not a hundred":  {map[string]any{"macroProtein": 1, "macroCarbs": 1, "macroLipids": 2}, "25 25 50"},
		"one missing":    {map[string]any{"macroProtein": "30.0", "macroCarbs": "45.0"}, "- - -"},
		"one below zero": {map[string]any{"macroProtein": "-1", "macroCarbs": "45.0", "macroLipids": "25.0"}, "- - -"},
		"nothing at all": {map[string]any{"macroProtein": "0", "macroCarbs": "0", "macroLipids": "0"}, "- - -"},
		"one no number":  {map[string]any{"macroProtein": "lots", "macroCarbs": "45.0", "macroLipids": "25.0"}, "- - -"},
		"one endless":    {map[string]any{"macroProtein": "Inf", "macroCarbs": "45.0", "macroLipids": "25.0"}, "- - -"},
	} {
		client, api = connected(t)
		api.Prefs = attempt.prefs
		api.Prefs["macroIndex"] = "6"

		if set, err = client.MacroTargets(t.Context()); err != nil {
			t.Fatal(err)
		}

		if got := value(
			set.ProteinShare,
		) + " " + value(
			set.CarbsShare,
		) + " " + value(
			set.FatShare,
		); got != attempt.want ||
			set.Mode != cronometer.ModeRatios || set.Protein != nil ||
			set.WeightGoal != nil {
			t.Errorf("ratios of %s: %s, want %s (%+v)", name, got, attempt.want, set)
		}
	}
}

// TestTargets: what the account aims at by nutrient, in Cronometer's order,
// a bound it does not have as none.
func TestTargets(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	if targets, err := client.Targets(t.Context()); err != nil || len(targets) != 0 {
		t.Fatalf("an account with no target: %v %v", targets, err)
	}

	fixedAccount(api)

	targets, err := client.Targets(t.Context())
	if err != nil || len(targets) != 5 {
		t.Fatalf("targets: %v %v", targets, err)
	}

	fiber := targets[4]
	if targets[0].NutrientID != 203 || !targets[0].Custom || value(targets[3].Min) != "1500" || targets[3].Custom ||
		fiber.NutrientID != 291 || value(fiber.Min) != "25" || fiber.Max != nil {
		t.Fatalf("targets: %+v", targets)
	}
}

// TestSetTargets: a target in grams is written as a preference and as its
// twin, with one decimal, and as the least and the most of the nutrient's
// own target, sent whole and custom; the weight goal is a preference alone,
// and sodium a target alone, of which a bound not given is kept.
func TestSetTargets(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	fixedAccount(api)

	err := client.SetTargets(t.Context(), cronometer.FixedTargets{
		Protein: new(160.0), Fat: new(120.26), WeightGoal: new(-1.5), SodiumMax: new(2000.0),
	})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]any{
		"macroIndex": "0", "weightGoal": "-1.5", "weightUnit": "Pounds",
		"targets.fixed.protein": "160.0", "targets.fixed.protein.max": "160.0",
		"targets.fixed.fats": "120.3", "targets.fixed.fats.max": "120.3",
		"targets.fixed.net.carbs": "30.0", "targets.fixed.net.carbs.max": "30.0",
	}
	if fmt.Sprint(api.Prefs) != fmt.Sprint(want) {
		t.Fatalf("preferences: %v, want %v", api.Prefs, want)
	}

	// The target of fat goes back as it was shown: not at all.
	for nutrient, kept := range map[int64]string{
		203:   "160 to 160, shown true, custom true",
		204:   "120.26 to 120.26, shown false, custom true",
		-1205: "30 to 30, shown true, custom true",
		307:   "1500 to 2000, shown true, custom true",
		291:   "25 to none, shown true, custom false",
	} {
		if got := bounds(t, api, nutrient); got != kept {
			t.Errorf("the target of %d: %s, want %s", nutrient, got, kept)
		}
	}

	// A nutrient with no target yet gains one, shown.
	api.Targets = api.Targets[:1]

	if err = client.SetTargets(
		t.Context(),
		cronometer.FixedTargets{NetCarbs: new(0.0), SodiumMin: new(500.0)},
	); err != nil {
		t.Fatal(err)
	}

	if net, sodium := bounds(t, api, -1205), bounds(t, api, 307); net != "0 to 0, shown true, custom true" ||
		sodium != "500 to none, shown true, custom true" || api.Prefs["targets.fixed.net.carbs.max"] != "0.0" {
		t.Fatalf(
			"net carbohydrates %s, sodium %s, the preference %v",
			net,
			sodium,
			api.Prefs["targets.fixed.net.carbs.max"],
		)
	}
}

// TestSetTargetsRefused: what cannot be set, and what an account in another
// mode is refused, change nothing: no preference and no target is written.
func TestSetTargetsRefused(t *testing.T) {
	t.Parallel()

	for name, attempt := range map[string]struct {
		mode    string
		targets cronometer.FixedTargets
		class   error
	}{
		"nothing":                       {"0", cronometer.FixedTargets{}, cronometer.ErrArgument},
		"protein below nothing":         {"0", cronometer.FixedTargets{Protein: new(-1.0)}, cronometer.ErrArgument},
		"more fat than can be":          {"0", cronometer.FixedTargets{Fat: new(1000.1)}, cronometer.ErrArgument},
		"carbohydrates that are none":   {"0", cronometer.FixedTargets{NetCarbs: new(math.NaN())}, cronometer.ErrArgument},
		"a weight a week over two":      {"0", cronometer.FixedTargets{WeightGoal: new(2.1)}, cronometer.ErrArgument},
		"a weight a week under two":     {"0", cronometer.FixedTargets{WeightGoal: new(-2.1)}, cronometer.ErrArgument},
		"too much sodium":               {"0", cronometer.FixedTargets{SodiumMax: new(20001.0)}, cronometer.ErrArgument},
		"sodium back to front":          {"0", cronometer.FixedTargets{SodiumMin: new(2.0), SodiumMax: new(1.0)}, cronometer.ErrArgument},
		"sodium's least over its most":  {"0", cronometer.FixedTargets{Protein: new(1.0), SodiumMin: new(2400.0)}, cronometer.ErrArgument},
		"sodium's most under its least": {"0", cronometer.FixedTargets{WeightGoal: new(1.0), SodiumMax: new(1400.0)}, cronometer.ErrArgument},
		"grams, for ratios":             {"6", cronometer.FixedTargets{Protein: new(1.0), WeightGoal: new(1.0)}, cronometer.ErrRefused},
		"grams, for no mode":            {"", cronometer.FixedTargets{NetCarbs: new(1.0)}, cronometer.ErrRefused},
	} {
		client, api := connected(t)
		fixedAccount(api)
		api.Prefs["macroIndex"] = attempt.mode

		if err := client.SetTargets(t.Context(), attempt.targets); !errors.Is(err, attempt.class) {
			t.Errorf("%s: %v", name, err)
		}

		if prefs, targets := asked(api, "/api/v2/set_pref"), asked(api, "/api/v2/edit_target"); prefs+targets != 0 {
			t.Errorf("%s: %d preferences and %d targets were written", name, prefs, targets)
		}
	}

	// The weight goal and sodium are of every mode.
	client, api := connected(t)
	fixedAccount(api)
	api.Prefs["macroIndex"] = "6"

	err := client.SetTargets(t.Context(), cronometer.FixedTargets{WeightGoal: new(2.0), SodiumMin: new(0.0)})
	if err != nil || api.Prefs["weightGoal"] != "2.0" || bounds(t, api, 307) != "0 to 2300, shown true, custom true" {
		t.Fatalf("a weight goal and sodium, for ratios: %v, %v, %s", err, api.Prefs["weightGoal"], bounds(t, api, 307))
	}
}

// TestSetTargetsNotTaken: a preference, or a target, that Cronometer
// answered it set and did not keep is ErrAnswer.
func TestSetTargetsNotTaken(t *testing.T) {
	t.Parallel()

	for name, targets := range map[string]cronometer.FixedTargets{
		"a preference": {WeightGoal: new(0.5)},
		"a target":     {SodiumMax: new(2000.0)},
		"both":         {Protein: new(100.0)},
	} {
		client, api := connected(t)
		fixedAccount(api)
		api.Forgetful = true

		if err := client.SetTargets(t.Context(), targets); !errors.Is(err, cronometer.ErrAnswer) {
			t.Errorf("%s that did not take: %v", name, err)
		}
	}

	// A bound set where the account had none, and still has none.
	client, api := connected(t)
	api.Forgetful = true

	err := client.SetTargets(t.Context(), cronometer.FixedTargets{SodiumMin: new(500.0)})
	if !errors.Is(err, cronometer.ErrAnswer) {
		t.Fatalf("a first target that did not take: %v", err)
	}
}

// TestSettingAnswered: a preference, or a target, is set when Cronometer
// says so in its own word, and when it says anything else it is ErrAnswer.
func TestSettingAnswered(t *testing.T) {
	t.Parallel()

	for name, set := range map[string]func(*cronometer.Client) error{
		"a preference": func(client *cronometer.Client) error {
			return client.SetTargets(t.Context(), cronometer.FixedTargets{WeightGoal: new(0.5)})
		},
		"a target": func(client *cronometer.Client) error {
			return client.SetTargets(t.Context(), cronometer.FixedTargets{SodiumMax: new(2000.0)})
		},
		"a share": func(client *cronometer.Client) error { return client.SetShares(t.Context(), 30, 40, 30) },
	} {
		for _, word := range []string{"PENDING", "success"} {
			client, api := connected(t)
			fixedAccount(api)
			api.Prefs["macroIndex"] = "6"
			api.SettingAnswers = word

			if err := set(client); !errors.Is(err, cronometer.ErrAnswer) {
				t.Errorf("%s answered %s: %v", name, word, err)
			}
		}
	}
}

// TestSetShares: the three shares are written as preferences, each with its
// decimal, for an account that sets its targets as ratios, and for no
// other; shares that are none, or that do not add up, are not sent.
func TestSetShares(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Prefs = map[string]any{"macroIndex": "6", "macroProtein": "20.0", "macroCarbs": "50.0", "macroLipids": "30.0"}

	if err := client.SetShares(t.Context(), 30, 45.5, 24.5); err != nil {
		t.Fatal(err)
	}

	if fmt.Sprint(api.Prefs) != "map[macroCarbs:45.5 macroIndex:6 macroLipids:24.5 macroProtein:30.0]" {
		t.Fatalf("preferences: %v", api.Prefs)
	}

	// Within a hundredth of a hundred is a hundred.
	if err := client.SetShares(t.Context(), 33.335, 33.33, 33.33); err != nil {
		t.Fatalf("three thirds: %v", err)
	}

	written := asked(api, "/api/v2/set_pref")

	for name, shares := range map[string][3]float64{
		"over a hundred":  {30, 45, 26},
		"under a hundred": {30, 45, 24.9},
		"one below zero":  {-10, 60, 50},
		"one over all":    {101, 0, -1},
		"one no number":   {math.NaN(), 50, 50},
	} {
		if err := client.SetShares(
			t.Context(),
			shares[0],
			shares[1],
			shares[2],
		); !errors.Is(
			err,
			cronometer.ErrArgument,
		) {
			t.Errorf("%s: %v", name, err)
		}
	}

	for _, mode := range []any{"0", "5", nil} {
		api.Prefs["macroIndex"] = mode

		if err := client.SetShares(t.Context(), 30, 40, 30); !errors.Is(err, cronometer.ErrRefused) {
			t.Errorf("shares, for the mode %v: %v", mode, err)
		}
	}

	if got := asked(api, "/api/v2/set_pref"); got != written {
		t.Fatalf("%d preferences were written for shares that cannot be set", got-written)
	}
}

// unread is what an error says of shares the account could not be read for.
const unread = "what the shares now are could not be read"

// failing has the API answer a 502 to a route from its nth request on.
func failing(api *cronometertest.API, route string, from int) {
	seen := 0

	api.Fail = func(path string) bool {
		if path == route {
			seen++
		}

		return path == route && seen >= from
	}
}

// TestSetSharesPutBack: when one of the three is refused, it and those set
// before it are set back to what they were, and the error says what the
// account then has, read from the account. It is ErrUnconfirmed when the
// account could not be read, and only then.
func TestSetSharesPutBack(t *testing.T) {
	t.Parallel()

	before := func() map[string]any {
		return map[string]any{"macroIndex": "6", "macroProtein": "20.0", "macroCarbs": "50.0", "macroLipids": "30.0"}
	}

	for name, attempt := range map[string]struct {
		arrange func(api *cronometertest.API)
		says    string
		prefs   string
	}{
		// Protein and carbohydrates are set, then set back.
		"the third refused, for good": {
			func(api *cronometertest.API) { api.PrefRefused = "macroLipids" },
			"the shares are as they were",
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]",
		},
		"the second refused, for good": {
			func(api *cronometertest.API) { api.PrefRefused = "macroCarbs" },
			"the shares are as they were",
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]",
		},
		// Refused once, the third is set back with the two before it.
		"the third refused once": {
			func(api *cronometertest.API) { api.PrefRefusedOnce = "macroLipids" },
			"the shares are as they were",
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]",
		},
		// The third took, whatever Cronometer answered of it: it is set
		// back with the two before it.
		"the third taken, and answered as not": {
			func(api *cronometertest.API) { api.PrefTakenAndRefused = "macroLipids" },
			"the shares are as they were",
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]",
		},
		// Protein had no value to go back to, and carbohydrates, which did,
		// is set back all the same.
		"the third refused, the first with nothing to go back to": {
			func(api *cronometertest.API) {
				delete(api.Prefs, "macroProtein")
				api.PrefRefused = "macroLipids"
			},
			`the shares were left changed in part: protein "30.0", carbohydrates "50.0", fat "30.0"`,
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:30.0]",
		},
		// Nothing is set after the first: it stays as it was set.
		"every setting after the first failing": {
			func(api *cronometertest.API) { failing(api, "/api/v2/set_pref", 2) },
			`the shares were left changed in part: protein "30.0", carbohydrates "50.0", fat "30.0"`,
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:30.0]",
		},
		// Nothing was set before the first, and it is put back and read
		// for all the same: a refusal may have taken.
		"the first refused, for good": {
			func(api *cronometertest.API) { api.PrefRefused = "macroProtein" },
			"the shares are as they were",
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]",
		},
		"the first refused, the account not to be read after": {
			func(api *cronometertest.API) {
				api.PrefRefused = "macroProtein"
				failing(api, "/api/v2/get_profile", 2)
			},
			unread,
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]",
		},
		// The account is read once before the shares are set, and not after.
		"the account not to be read after": {
			func(api *cronometertest.API) {
				api.PrefRefused = "macroCarbs"
				failing(api, "/api/v2/get_profile", 2)
			},
			unread,
			"map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]",
		},
	} {
		client, api := connected(t)
		api.Prefs = before()
		attempt.arrange(api)

		// Three shares that are none of those the account has.
		err := client.SetShares(t.Context(), 30, 45, 25)
		if !errors.Is(err, cronometer.ErrRefused) || !strings.Contains(said(err), attempt.says) ||
			errors.Is(err, cronometer.ErrUnconfirmed) != (attempt.says == unread) ||
			fmt.Sprint(api.Prefs) != attempt.prefs {
			t.Errorf("%s: %v, the account has %v", name, err, api.Prefs)
		}
	}
}

// TestSetSharesUnanswered: shares Cronometer set and gave no answer for are
// set back, and are not ErrUnconfirmed once the account says what it has;
// they are when the account cannot be read.
func TestSetSharesUnanswered(t *testing.T) {
	t.Parallel()

	const before = "map[macroCarbs:50.0 macroIndex:6 macroLipids:30.0 macroProtein:20.0]"

	for says, arrange := range map[string]func(api *cronometertest.API){
		"the shares are as they were": func(*cronometertest.API) {},
		unread:                        func(api *cronometertest.API) { failing(api, "/api/v2/get_profile", 2) },
	} {
		client, api := lossy(t, "/api/v2/set_pref")
		api.Prefs = map[string]any{
			"macroIndex": "6", "macroProtein": "20.0", "macroCarbs": "50.0", "macroLipids": "30.0",
		}
		arrange(api)

		err := client.SetShares(t.Context(), 30, 45, 25)
		if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(said(err), says) ||
			errors.Is(err, cronometer.ErrUnconfirmed) != (says == unread) ||
			strings.Contains(said(err), "did not say whether") != (says == unread) ||
			fmt.Sprint(api.Prefs) != before {
			t.Errorf("%s: %v, the account has %v", says, err, api.Prefs)
		}

		// Protein was set, and set back.
		if got := asked(api, "/api/v2/set_pref"); got != 2 {
			t.Errorf("%s: %d preferences were written", says, got)
		}
	}
}

// TestSetSharesNotSent: shares whose first setting was not sent change
// nothing, and are that failure alone, with nothing put back and nothing
// read: no connection, or the caller gone. One not sent after another was
// set is put back and read as any other.
func TestSetSharesNotSent(t *testing.T) {
	t.Parallel()

	gone, leave := context.WithCancel(t.Context())
	defer leave()

	for name, attempt := range map[string]struct {
		meddling meddling
		leaves   bool
		is       error
		written  int
		read     int
		says     string
	}{
		"no connection for the first": {
			meddling{path: "/api/v2/set_pref", from: 1}, false, errNoLine, 0, 1, "",
		},
		"the caller gone before the first": {
			meddling{path: "/api/v2/get_profile", after: leave}, true, context.Canceled, 0, 1, "",
		},
		// Protein is set, and no setting back is sent: the account says so.
		"no connection for the second": {
			meddling{path: "/api/v2/set_pref", from: 2},
			false, errNoLine, 1, 2,
			`the shares were left changed in part: protein "30.0", carbohydrates "50.0", fat "30.0"`,
		},
	} {
		api := cronometertest.New()
		t.Cleanup(api.Close)

		api.Prefs = map[string]any{
			"macroIndex": "6", "macroProtein": "20.0", "macroCarbs": "50.0", "macroLipids": "30.0",
		}
		// An account that cannot be read after: one that is, is not
		// ErrUnconfirmed whatever was sent.
		if attempt.says == "" {
			failing(api, "/api/v2/get_profile", 2)
		}

		attempt.meddling.base = api.Client().Transport
		client := cronometer.New(account(), cronometer.Options{
			BaseURL: api.URL, HTTP: &http.Client{Transport: &attempt.meddling},
		})

		ctx := t.Context()
		if attempt.leaves {
			ctx = gone
		}

		err := client.SetShares(ctx, 30, 45, 25)
		if !errors.Is(err, attempt.is) || errors.Is(err, cronometer.ErrUnconfirmed) ||
			!strings.Contains(said(err), attempt.says) || strings.Contains(said(err), unread) {
			t.Errorf("%s: %v", name, err)
		}

		if written, read := asked(
			api,
			"/api/v2/set_pref",
		), asked(
			api,
			"/api/v2/get_profile",
		); written != attempt.written ||
			read != attempt.read {
			t.Errorf("%s: %d preferences were written and the account was read %d times", name, written, read)
		}
	}
}

// TestSetSharesNotTaken: shares Cronometer answered it set and did not keep
// are ErrAnswer; kept as numbers where they were sent as text, they are
// the same shares.
func TestSetSharesNotTaken(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Prefs = map[string]any{"macroIndex": "6", "macroProtein": "20.0", "macroCarbs": "50.0", "macroLipids": "30.0"}
	api.Forgetful = true

	if err := client.SetShares(t.Context(), 30, 40, 30); !errors.Is(err, cronometer.ErrAnswer) {
		t.Fatalf("shares that did not take: %v", err)
	}

	api.Forgetful, api.PrefsAsNumbers = false, true

	if err := client.SetShares(t.Context(), 30, 40.5, 29.5); err != nil {
		t.Fatalf("shares kept as numbers: %v, %v", err, api.Prefs)
	}
}

// TestSetTargetsBetween: a write that fails after others were made leaves
// the account between what it had and what was asked, and the error says
// how many were made; one that fails first says no such thing.
func TestSetTargetsBetween(t *testing.T) {
	t.Parallel()

	asked := cronometer.FixedTargets{Protein: new(160.0), WeightGoal: new(1.0), SodiumMax: new(2000.0)}

	// Three preferences, protein's, its twin and the weight goal, then two
	// rows, protein's and sodium's.
	for from, says := range map[int]string{
		1: "",
		2: "1 of the 5 writes",
		3: "2 of the 5 writes",
	} {
		client, api := connected(t)
		fixedAccount(api)
		failing(api, "/api/v2/set_pref", from)

		err := client.SetTargets(t.Context(), asked)
		if !errors.Is(err, cronometer.ErrRefused) || strings.Contains(said(err), "writes") != (says != "") ||
			!strings.Contains(said(err), says) {
			t.Errorf("the preferences failing from the %dth: %v", from, err)
		}
	}

	client, api := connected(t)
	fixedAccount(api)
	failing(api, "/api/v2/edit_target", 2)

	if err := client.SetTargets(t.Context(), asked); !errors.Is(err, cronometer.ErrRefused) ||
		!strings.Contains(said(err), "4 of the 5 writes") {
		t.Fatalf("the second row failing: %v", err)
	}

	// The preferences are written before the rows.
	client, api = connected(t)
	fixedAccount(api)

	if err := client.SetTargets(t.Context(), asked); err != nil {
		t.Fatal(err)
	}

	row := false

	for _, request := range api.Requests() {
		switch request.Path {
		case "/api/v2/edit_target":
			row = true
		case "/api/v2/set_pref":
			if row {
				t.Fatal("a preference was written after a row")
			}
		}
	}

	// Kept as numbers where they were sent as text, they are the same
	// targets.
	client, api = connected(t)
	fixedAccount(api)
	api.PrefsAsNumbers = true

	if err := client.SetTargets(t.Context(), asked); err != nil {
		t.Fatalf("targets kept as numbers: %v, %v", err, api.Prefs)
	}
}

// TestAsGiven: the schedules and the templates of the targets, the fasts
// and their summary are what Cronometer answered, as it answered; fasts
// are asked for by the rule's body, and not back to front.
func TestAsGiven(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	schedules, err := client.MacroSchedules(t.Context())
	if err != nil || !strings.Contains(string(schedules), `"schedules":[{"dayOfWeek":1,"templateId":7}]`) {
		t.Fatalf("schedules: %s %v", schedules, err)
	}

	templates, err := client.MacroTemplates(t.Context())
	if err != nil || !strings.Contains(string(templates), `"templates":[{"id":9007199254740993,"name":"Rest day"}]`) {
		t.Fatalf("templates: %s %v", templates, err)
	}

	fasts, err := client.Fasts(t.Context(), day(t, "2026-03-06"), day(t, march7))
	if err != nil || !strings.Contains(string(fasts), `"start":"2026-3-6"`) ||
		!strings.Contains(string(fasts), `"end":"2026-3-7"`) {
		t.Fatalf("fasts: %s %v", fasts, err)
	}

	stats, err := client.FastingStats(t.Context())
	if err != nil || !strings.Contains(string(stats), `"longestFastHours":18.25`) {
		t.Fatalf("the fasts summed up: %s %v", stats, err)
	}

	made := len(api.Requests())

	for name, days := range map[string][2]cronometer.Day{
		"back to front": {day(t, march7), day(t, "2026-03-06")},
		"from no day":   {{}, day(t, march7)},
		"to no day":     {day(t, march7), {}},
	} {
		if _, err = client.Fasts(t.Context(), days[0], days[1]); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := len(api.Requests()); got != made {
		t.Fatalf("%d requests for fasts that cannot be asked for", got-made)
	}
}
