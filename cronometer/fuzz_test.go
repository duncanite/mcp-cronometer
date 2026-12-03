package cronometer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/duncanite/mcp-cronometer/cronometer"
)

// FuzzParseDay: a text is refused with ErrArgument or is a day that writes
// itself back as that text.
func FuzzParseDay(f *testing.F) {
	for _, seed := range []string{"2026-03-07", "2024-02-29", "2026-3-7", "", "9999-12-31", "2026-02-30"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {
		parsed, err := cronometer.ParseDay(text)

		switch {
		case err == nil && parsed.String() != text:
			t.Fatalf("%q was read as %s", text, parsed)
		case err != nil && !errors.Is(err, cronometer.ErrArgument):
			t.Fatalf("%q: %v", text, err)
		}
	})
}

// FuzzParseClock: a text is refused with ErrArgument or is a time that
// writes itself back as that text, with its seconds.
func FuzzParseClock(f *testing.F) {
	for _, seed := range []string{"08:05", "23:59:59", "24:00", "", "8:5", "00:00:60"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, text string) {
		parsed, err := cronometer.ParseClock(text)

		switch {
		case err == nil && parsed.String() != text && parsed.String() != text+":00":
			t.Fatalf("%q was read as %s", text, parsed)
		case err != nil && !errors.Is(err, cronometer.ErrArgument):
			t.Fatalf("%q: %v", text, err)
		}
	})
}

// FuzzAnswer: whatever Cronometer answers, under whatever status, a call
// returns, with a result or with one of the package's errors.
func FuzzAnswer(f *testing.F) {
	f.Add(200, []byte(`{"id":1,"sessionKey":"k","timezone":"UTC","diary":[{"type":"Serving","servingId":1}]}`))
	f.Add(200, []byte(`{"result":"FAIL","error":"Token Authorization failed"}`))
	f.Add(200, []byte(`{"id":1,"sessionKey":"k","diary":[1,"x",null,{"servingId":"a"}],"summary":7}`))
	f.Add(
		200,
		[]byte(`{"id":1,"sessionKey":"k","timezone":"UTC","noteId":1,"diary":[{"type":"Note","noteId":1,"day":7}]}`),
	)
	f.Add(
		200,
		[]byte(
			`{"id":1,"sessionKey":"k","prefs":[{"weightInKG":80},7],"activitiesMap":{"a":{"id":"x"}},"activities":[1]}`,
		),
	)
	f.Add(
		200,
		[]byte(`{"id":1,"sessionKey":"k","metrics":[{"id":1,"units":[7]}],"data":[{"day":"2026-02-30"},{"day":1}]}`),
	)
	f.Add(200, []byte(`{"id":1,"sessionKey":"k","servings":[{"count":"x"},{"food":{"measures":[1]},"serving":7}]}`))
	f.Add(
		200,
		[]byte(
			`{"id":1,"sessionKey":"k","source":"Custom","measures":[7,{"id":"x","value":"y"}],"nutrients":[1,{"id":205}],"translations":7}`,
		),
	)
	f.Add(
		200,
		[]byte(
			`{"id":1,"sessionKey":"k","source":"Custom","ingredients":[{}],"defaultMeasureId":2,"measures":[{"id":2,"name":"full recipe"}],"foods":[{"id":1,"translations":[{}],"ingredients":[1]}]}`,
		),
	)
	f.Add(
		200,
		[]byte(
			`{"id":"j","sessionKey":"k","progress":100,"result":{"entries":[{"ingredient":{"foodId":1,"grams":1}},7]}}`,
		),
	)
	f.Add(200, []byte(`{"id":"1","sessionKey":"k","isError":true,"message":7}`))
	f.Add(
		200,
		[]byte(
			`{"id":1,"sessionKey":"k","result":"SUCCESS","prefs":[{"macroIndex":"0"},{"macroIndex":"6"}],"targets":[{"id":307,"min":"x"},7]}`,
		),
	)
	f.Add(401, []byte(``))
	f.Add(200, []byte(`[]`))
	f.Add(204, []byte(`{"id":"1","sessionKey":7}`))

	f.Fuzz(func(t *testing.T, status int, answer []byte) {
		if status < 200 || status > 599 {
			t.Skip("no status a server answers a request with")
		}

		// No server: one a run, at the fuzzer's pace, leaves the machine
		// with no port to give.
		client := cronometer.New(account(), cronometer.Options{
			HTTP: &http.Client{Transport: answering{status: status, answer: answer}},
		})
		today, _ := cronometer.ParseDay(march7)

		for name, call := range map[string]func() error{
			"Diary": func() error {
				_, err := client.Diary(t.Context(), today)

				return err
			},
			"Remove": func() error {
				return client.Remove(t.Context(), today, cronometer.Ref{Kind: cronometer.KindServing, ID: "1"})
			},
			"AddNote": func() error {
				_, err := client.AddNote(t.Context(), cronometer.Note{Day: today, Text: "x"})

				return err
			},
			"ChangeNote": func() error { return client.ChangeNote(t.Context(), today, "1", "x") },
			"Activities": func() error {
				_, err := client.Activities(t.Context())

				return err
			},
			"AddExercise": func() error {
				_, err := client.AddExercise(t.Context(), cronometer.Exercise{Day: today, Minutes: 1})

				return err
			},
			"Metrics": func() error {
				_, err := client.Metrics(t.Context())

				return err
			},
			"Biometrics": func() error {
				_, err := client.Biometrics(t.Context(), 1, 1, today, today)

				return err
			},
			"AddBiometric": func() error {
				_, err := client.AddBiometric(t.Context(), cronometer.Biometric{Day: today})

				return err
			},
			"Recent": func() error {
				_, err := client.Recent(t.Context())

				return err
			},
			"AddFood": func() error {
				_, err := client.AddFood(t.Context(), cronometer.CustomFood{Name: "x", Serving: "bar", Grams: 1})

				return err
			},
			"ChangeFood": func() error {
				return client.ChangeFood(t.Context(), 1, cronometer.FoodChange{
					Serving: new("2 bars"), Grams: new(2.0), Nutrients: map[int64]float64{205: 1, 9: 1},
				})
			},
			"RetireFood": func() error { return client.RetireFood(t.Context(), 1) },
			"AddRecipe": func() error {
				_, err := client.AddRecipe(t.Context(), cronometer.Recipe{
					Name: "x", Serving: "bowl", Ingredients: []cronometer.Ingredient{{FoodID: 1, Grams: 1}},
				})

				return err
			},
			"ChangeRecipe": func() error {
				return client.ChangeRecipe(t.Context(), 1, cronometer.RecipeChange{
					Grams: new(2.0), Ingredients: []cronometer.Ingredient{{FoodID: 1, Grams: 1}},
				})
			},
			"RemoveRecipe": func() error { return client.RemoveRecipe(t.Context(), 1, false) },
			"Forget":       func() error { return client.Forget(t.Context(), 1) },
			"ImportRecipe": func() error {
				// A job that is never read is given up at once.
				soon, cancel := context.WithTimeout(t.Context(), time.Millisecond)
				defer cancel()

				_, err := client.ImportRecipe(soon, "x")
				if errors.Is(err, context.DeadlineExceeded) {
					return nil
				}

				return err
			},
			"MacroTargets": func() error {
				_, err := client.MacroTargets(t.Context())

				return err
			},
			"Targets": func() error {
				_, err := client.Targets(t.Context())

				return err
			},
			"SetTargets": func() error {
				return client.SetTargets(t.Context(), cronometer.FixedTargets{
					Protein: new(1.0), WeightGoal: new(1.0), SodiumMin: new(1.0),
				})
			},
			"SetShares": func() error { return client.SetShares(t.Context(), 30, 40, 30) },
			"Fasts": func() error {
				_, err := client.Fasts(t.Context(), today, today)

				return err
			},
			"FastingStats": func() error {
				_, err := client.FastingStats(t.Context())

				return err
			},
			"MacroSchedules": func() error {
				_, err := client.MacroSchedules(t.Context())

				return err
			},
			"MacroTemplates": func() error {
				_, err := client.MacroTemplates(t.Context())

				return err
			},
			"Complete": func() error { return client.Complete(t.Context(), today, true) },
			"Copy":     func() error { return client.Copy(t.Context(), today.Add(-1), today) },
		} {
			if err := call(); err != nil && !classed(err) {
				t.Fatalf("%s, HTTP %d %q: %v", name, status, answer, err)
			}
		}
	})
}

// FuzzBarcode: whatever is given for a product's code, a food is made
// with it or it is ErrArgument.
func FuzzBarcode(f *testing.F) {
	for _, seed := range []string{"4006381333931", "0 49000 05010 3", "9638-5074", "04252614", "", "4006G81333931", "１"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, code string) {
		client := cronometer.New(account(), cronometer.Options{
			HTTP: &http.Client{
				Transport: answering{status: http.StatusOK, answer: []byte(`{"id":1,"sessionKey":"k"}`)},
			},
		})

		_, err := client.AddFood(t.Context(), cronometer.CustomFood{
			Name: "x", Serving: "bar", Grams: 1, Barcodes: []string{code},
		})
		if err != nil && !errors.Is(err, cronometer.ErrArgument) {
			t.Fatalf("the code %q: %v", code, err)
		}
	})
}

// answering is a transport that answers every request with one status and
// one body.
type answering struct {
	status int
	answer []byte
}

func (a answering) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: a.status,
		Header:     http.Header{},
		Body:       io.NopCloser(bytes.NewReader(a.answer)),
	}, nil
}
