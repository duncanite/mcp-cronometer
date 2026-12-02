package cronometer_test

// A note is written through the route the application uploads a diary's
// photos to (docs/design.md, "The rules"): a form, the session among its
// fields. On top of that rule the package promises:
//
//   - a note is stamped with the offset the account's time zone had on the
//     note's own day, at its own time;
//   - a change keeps what the note holds beside its text: its day, its
//     place, its time and offset, its photo;
//   - a session Cronometer forgot is asked for again, once, on this route
//     too.

import (
	"errors"
	"fmt"
	"testing"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/cronometer/cronometertest"
)

// july7 is a day of the other half of the year: the fake's time zone has
// another offset on it.
const (
	july7     = "2026-07-07"
	july7Wire = "2026-7-7"
)

// form is the fields of the last form the API was sent.
func form(t *testing.T, api *cronometertest.API) [][2]string {
	t.Helper()

	requests := api.Requests()
	last := requests[len(requests)-1]

	if last.Path != "/photoupload" || last.Form == nil {
		t.Fatalf("the last request is %s %s, no form", last.Method, last.Path)
	}

	return last.Form
}

// TestAddNote: a note is one form, in the rule's fields: the time in full,
// the offset of the note's own day.
func TestAddNote(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	at, err := cronometer.ParseClock("08:05")
	if err != nil {
		t.Fatal(err)
	}

	id, err := client.AddNote(t.Context(), cronometer.Note{Day: day(t, march7), Time: at, Group: 2, Text: "ate late"})
	if err != nil {
		t.Fatal(err)
	}

	want := [][2]string{
		{"action", "diaryImage"},
		{"sessionKey", "session-1"},
		{"noteId", "0"},
		{"day", march7Wire},
		{"order", "131073"},
		{"deleteExistingPhoto", "true"},
		{"noteText", "ate late"},
		// Auckland is thirteen hours ahead in March, and twelve in July.
		{"time", "08:05:00"},
		{"offset", "780"},
	}
	if got := form(t, api); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("the form: %v, want %v", got, want)
	}

	if logged := api.Entries(march7Wire); len(logged) != 1 || logged[0]["text"] != "ate late" ||
		fmt.Sprint(logged[0]["noteId"]) != id || id == "" {
		t.Fatalf("logged %v, answered %q", logged, id)
	}

	if _, err = client.AddNote(t.Context(), cronometer.Note{Day: day(t, july7), Time: at, Text: "x"}); err != nil {
		t.Fatal(err)
	}

	if got := form(t, api); got[8] != [2]string{"offset", "720"} || got[3] != [2]string{"day", july7Wire} ||
		got[4] != [2]string{"order", "1"} {
		t.Fatalf("a note of another season: %v", got)
	}

	// On the day the clocks change, the offset is the one of the note's
	// own time: Auckland's go back at three on the fifth of April, and
	// forward at two on the twenty-seventh of September.
	for _, stamped := range []struct{ day, time, offset string }{
		{"2026-04-05", "01:00", "780"},
		{"2026-04-05", "04:00", "720"},
		{"2026-09-27", "01:00", "720"},
		{"2026-09-27", "04:00", "780"},
	} {
		at, err = cronometer.ParseClock(stamped.time)
		if err != nil {
			t.Fatal(err)
		}

		if _, err = client.AddNote(
			t.Context(),
			cronometer.Note{Day: day(t, stamped.day), Time: at, Text: "x"},
		); err != nil {
			t.Fatal(err)
		}

		if got := form(t, api); got[8] != [2]string{"offset", stamped.offset} {
			t.Errorf("a note at %s on %s: %v, want the offset %s", stamped.time, stamped.day, got[8], stamped.offset)
		}
	}

	sent := len(api.Requests())

	for name, bad := range map[string]cronometer.Note{
		"no day":          {Text: "x"},
		"no text":         {Day: day(t, march7), Text: " \n"},
		"a group below 0": {Day: day(t, march7), Group: -1, Text: "x"},
		"a group above 7": {Day: day(t, march7), Group: 8, Text: "x"},
	} {
		if _, err = client.AddNote(t.Context(), bad); !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := len(api.Requests()); got != sent {
		t.Fatalf("%d requests for notes that cannot be sent", got-sent)
	}
}

// TestAddNoteNoZone: an account with no time zone has no offset to stamp a
// note with, and is sent no note.
func TestAddNoteNoZone(t *testing.T) {
	t.Parallel()

	client, api := connected(t)
	api.Zone = ""

	_, err := client.AddNote(t.Context(), cronometer.Note{Day: day(t, march7), Text: "x"})
	if !errors.Is(err, cronometer.ErrRefused) {
		t.Fatalf("a note for an account with no time zone: %v", err)
	}

	for _, request := range api.Requests() {
		if request.Path == "/photoupload" {
			t.Fatal("the note was sent")
		}
	}
}

// TestChangeNote: a change sends the note back where it is, as the diary
// gave it, with its time and offset when it has them, and keeps its photo.
func TestChangeNote(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	timed := api.Log(march7Wire, map[string]any{
		"type": "Note", "text": "old", "order": 2<<16 | 4, "time": "13:45:00", "offset": -480,
	})
	bare := api.Log(march7Wire, map[string]any{"type": "Note", "text": "older", "order": 3<<16 | 1})
	food := api.Log(march7Wire, oats(1, 40))

	if err := client.ChangeNote(t.Context(), day(t, march7), timed, "new"); err != nil {
		t.Fatal(err)
	}

	want := [][2]string{
		{"action", "diaryImage"},
		{"sessionKey", "session-1"},
		{"noteId", timed},
		// The day as the diary gave it, with the zeros a request leaves out.
		{"day", march7},
		{"order", "131076"},
		{"deleteExistingPhoto", "false"},
		{"noteText", "new"},
		{"time", "13:45:00"},
		{"offset", "-480"},
	}
	if got := form(t, api); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("the form: %v, want %v", got, want)
	}

	if err := client.ChangeNote(t.Context(), day(t, march7), bare, "newer"); err != nil {
		t.Fatal(err)
	}

	if got := form(t, api); len(got) != 7 || got[6] != [2]string{"noteText", "newer"} {
		t.Fatalf("a note with no time: %v", got)
	}

	logged := api.Entries(march7Wire)
	if len(logged) != 3 || logged[0]["text"] != "new" || logged[0]["time"] != "13:45:00" ||
		logged[0]["offset"] != -480 ||
		logged[1]["text"] != "newer" ||
		logged[1]["time"] != nil {
		t.Fatalf("the notes: %v", logged)
	}

	sent := len(api.Requests())

	// The diary is read, and no form follows.
	for name, attempt := range map[string]struct{ id, text string }{
		"an id that is none": {"12", "x"},
		"a serving's id":     {food, "x"},
		"no id":              {"", "x"},
	} {
		err := client.ChangeNote(t.Context(), day(t, march7), attempt.id, attempt.text)
		if !errors.Is(err, cronometer.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if err := client.ChangeNote(t.Context(), day(t, march7), timed, " "); !errors.Is(err, cronometer.ErrArgument) {
		t.Fatalf("no text: %v", err)
	}

	for _, request := range api.Requests()[sent:] {
		if request.Path == "/photoupload" {
			t.Fatal("a change that cannot be made was sent")
		}
	}

	// A note the diary gives with no place in the day is not sent back
	// without one.
	placeless := api.Log(march7Wire, map[string]any{"type": "Note", "text": "nowhere"})
	sent = len(api.Requests())

	err := client.ChangeNote(t.Context(), day(t, march7), placeless, "x")
	if after := api.Requests(); !errors.Is(err, cronometer.ErrAnswer) || len(after) != sent+1 ||
		after[sent].Path != "/api/v2/get_diary" {
		t.Fatalf("a note with no place: %v, %d requests", err, len(after)-sent)
	}

	api.NoteAnswers = "12"

	if err := client.ChangeNote(t.Context(), day(t, march7), timed, "x"); !errors.Is(err, cronometer.ErrAnswer) {
		t.Fatalf("a change answered for another note: %v", err)
	}
}

// TestNoteSessionRenewed: the route says a session it forgot in its own
// word; the session is asked for again, once, and the form is sent again
// with the new one.
func TestNoteSessionRenewed(t *testing.T) {
	t.Parallel()

	client, api := connected(t)

	if _, err := client.Search(t.Context(), "oats"); err != nil {
		t.Fatal(err)
	}

	api.Expire()

	if _, err := client.AddNote(t.Context(), cronometer.Note{Day: day(t, march7), Text: "x"}); err != nil {
		t.Fatalf("after the session was forgotten: %v", err)
	}

	if got := api.Logins(); got != 2 {
		t.Fatalf("%d logins, want 2", got)
	}

	if got := form(t, api); got[1] != [2]string{"sessionKey", "session-2"} {
		t.Fatalf("the form sent again: %v", got)
	}

	if logged := api.Entries(march7Wire); len(logged) != 1 {
		t.Fatalf("logged %v, want one note", logged)
	}
}
