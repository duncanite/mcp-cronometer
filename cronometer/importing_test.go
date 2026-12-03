package cronometer_test

// Cronometer reads a list of ingredients in its own time: it is asked for
// what it read until it has it (docs/design.md, "The rules"). On top of the
// rules the package promises:
//
//   - a line read with no food, or with no weight, is no ingredient;
//   - a reading that fails, and one that ends with nothing read, are
//     errors of the package;
//   - the asking stops when its caller gives up.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// line is a line of ingredients as the API writes one it read.
func line(written, read string, food, measure int64, grams float64, sized bool) map[string]any {
	return map[string]any{
		"amountSearchString": "Optional[1.0]", "unitSearchString": "", "rawIngredientImport": written,
		"description": read, "servingSizeMatchFound": sized, "topKFoodIds": []int64{food, 449773},
		"ingredient": map[string]any{
			"measureId": measure, "translationId": 0, "foodId": food, "id": 0, "grams": grams, "value": grams,
		},
	}
}

// hotDog is what the API reads a hot dog's ingredients as: two lines
// matched, one with neither a food nor a weight, one with no weight, one
// with no food.
func hotDog() map[string]any {
	return map[string]any{
		"recipe": map[string]any{"name": "Classic Hot Dog Bun", "id": 0},
		"entries": []any{
			line("one hot dog", "hot dog", 4572, 12695, 45, true),
			line("a pinch of love", "love", 0, 0, 0, false),
			line("bun", "bun", 456806, 1030841, 43, false),
			line("ketchup", "ketchup", 449782, 992859, 0, true),
			line("5 g of salt", "salt", 0, 0, 5, false),
		},
	}
}

// TestImportRecipe: the list is sent by the rule's body, and Cronometer
// asked for what it read, by the job's id, until it has it; the lines read
// as a weight of a food are the recipe's, the others are not.
func TestImportRecipe(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Import = cronometertest.Import{Reading: 2, Read: hotDog()}

	read, err := client.ImportRecipe(t.Context(), "one hot dog\na pinch of love\nbun\nketchup")
	if err != nil {
		t.Fatal(err)
	}

	want := cronometer.Imported{
		Name: "Classic Hot Dog Bun",
		Matched: []cronometer.Match{
			{
				Line:      "one hot dog",
				Read:      "hot dog",
				FoodID:    4572,
				MeasureID: 12695,
				Grams:     45,
				Sized:     true,
				Others:    []int64{4572, 449773},
			},
			{Line: "bun", Read: "bun", FoodID: 456806, MeasureID: 1030841, Grams: 43, Others: []int64{456806, 449773}},
		},
		Unmatched: []cronometer.Match{
			{Line: "a pinch of love", Read: "love", Others: []int64{0, 449773}},
			{
				Line:      "ketchup",
				Read:      "ketchup",
				FoodID:    449782,
				MeasureID: 992859,
				Sized:     true,
				Others:    []int64{449782, 449773},
			},
			{Line: "5 g of salt", Read: "salt", Grams: 5, Others: []int64{0, 449773}},
		},
	}
	if fmt.Sprint(read) != fmt.Sprint(want) {
		t.Fatalf("read %+v, want %+v", read, want)
	}

	if got := read.Matched[0].Ingredient(); got != (cronometer.Ingredient{FoodID: 4572, Grams: 45, MeasureID: 12695}) {
		t.Fatalf("the first line as an ingredient: %+v", got)
	}

	// The list, then twice that it is being read, then what it was read as.
	if started, polls := asked(api, "/api/v2/import_recipe"), asked(api, "/api/v2/poll_async_result"); started != 1 ||
		polls != 2 || api.Import.Text != "one hot dog\na pinch of love\nbun\nketchup" {
		t.Fatalf("%d lists sent and %d askings, of %q", started, polls, api.Import.Text)
	}

	requests := api.Requests()

	poll := body(t, requests[len(requests)-1])
	if poll["futureId"] != cronometertest.ImportJob || poll["resultType"] != "recipe" {
		t.Fatalf("asked with %v", poll)
	}

	for _, sent := range requests {
		if sent.Path == "/api/v2/import_recipe" {
			if first := body(t, sent); first["url"] != "" || first["enable_async"] != true {
				t.Fatalf("the list was sent as %v", first)
			}
		}
	}
}

// TestImportRecipeAtOnce: a list read by the first answer is asked for no
// more.
func TestImportRecipeAtOnce(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Import = cronometertest.Import{Read: hotDog()}

	read, err := client.ImportRecipe(t.Context(), "one hot dog")
	if err != nil || len(read.Matched) != 2 || asked(api, "/api/v2/poll_async_result") != 0 {
		t.Fatalf("read %+v, %v, asked %d times", read, err, asked(api, "/api/v2/poll_async_result"))
	}
}

// TestImportRecipeFails: a reading Cronometer says failed is ErrRefused, at
// the start or after; one that ends with nothing read is ErrAnswer; no
// list is not sent.
func TestImportRecipeFails(t *testing.T) {
	t.Parallel()

	for name, attempt := range map[string]struct {
		reading cronometertest.Import
		class   error
		polls   int
	}{
		"failed at the start":       {cronometertest.Import{Failed: "Too many ingredients"}, cronometer.ErrRefused, 0},
		"ended with nothing read":   {cronometertest.Import{}, cronometer.ErrAnswer, 0},
		"ended later, nothing read": {cronometertest.Import{Reading: 1}, cronometer.ErrAnswer, 1},
	} {
		client, api := connected(t)
		api.Import = attempt.reading

		// A reading that ends is not asked about for ever.
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)

		_, err := client.ImportRecipe(ctx, "one hot dog")

		cancel()

		if !errors.Is(err, attempt.class) || asked(api, "/api/v2/poll_async_result") != attempt.polls {
			t.Errorf("%s: %v, asked %d times", name, err, asked(api, "/api/v2/poll_async_result"))
		}
	}

	client, api := connected(t)

	if _, err := client.ImportRecipe(t.Context(), " \n"); !errors.Is(err, cronometer.ErrArgument) ||
		len(api.Requests()) != 0 {
		t.Fatalf("no list: %v, %d requests", err, len(api.Requests()))
	}
}

// TestImportRecipeGivenUp: the asking stops when its caller gives up, at
// once, with the caller's own error: here in the middle of the third wait,
// which is a second long.
func TestImportRecipeGivenUp(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Import = cronometertest.Import{Reading: 1000, Read: hotDog()}

	// Logged in before the clock starts.
	if _, err := client.Search(t.Context(), "oats"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	started := time.Now()

	_, err := client.ImportRecipe(ctx, "one hot dog")
	if waited := time.Since(started); !errors.Is(err, context.DeadlineExceeded) || waited > 1450*time.Millisecond {
		t.Fatalf("given up after %s: %v", waited, err)
	}
}

// TestImportRecipeAsksLessOften: Cronometer is asked a quarter of a second
// after the first answer, then after twice as long each time, and never
// less often than every second: four times in the first three seconds and
// a third.
func TestImportRecipeAsksLessOften(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Import = cronometertest.Import{Reading: 1000, Read: hotDog()}

	if _, err := client.Search(t.Context(), "oats"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3300*time.Millisecond)
	defer cancel()

	if _, err := client.ImportRecipe(ctx, "one hot dog"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}

	// At 0.25, 0.75, 1.75 and 2.75 seconds; the next would be at 3.75.
	if polls := asked(api, "/api/v2/poll_async_result"); polls != 4 {
		t.Fatalf("asked %d times in 3.3s, want 4", polls)
	}
}

// scripted is a transport that answers the login with a session, and any
// other request with one body.
type scripted struct {
	answer string
	asked  *atomic.Int64
}

func (s scripted) RoundTrip(request *http.Request) (*http.Response, error) {
	body := s.answer
	if request.URL.Path == "/api/v2/login" {
		body = `{"id":1,"sessionKey":"k"}`
	} else {
		s.asked.Add(1)
	}

	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: request,
	}, nil
}

// TestImportRecipeNoJob: a reading that is given no id cannot be asked
// about: it is ErrAnswer, and nothing is asked.
func TestImportRecipeNoJob(t *testing.T) {
	t.Parallel()

	var requests atomic.Int64

	client := cronometer.New(account(), cronometer.Options{HTTP: &http.Client{
		Transport: scripted{answer: `{"isError":false,"progress":10,"message":"Reading"}`, asked: &requests},
	}})

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	if _, err := client.ImportRecipe(
		ctx,
		"one hot dog",
	); !errors.Is(err, cronometer.ErrAnswer) ||
		requests.Load() != 1 {
		t.Fatalf("a reading with no id: %v, %d requests after the login", err, requests.Load())
	}
}
