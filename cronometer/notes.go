package cronometer

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Note is a note to put in a day's diary.
type Note struct {
	Day  Day
	Time Clock
	// Group is the number of one of the account's groups.
	Group int
	Text  string
}

// noteAnswer is what the route a note is written through answers: the note
// as it is kept.
type noteAnswer struct {
	NoteID json.Number `json:"noteId"`
}

// AddNote puts a note in a day's diary and returns its id. The note is
// stamped with the time zone the account had on that day at that time, so
// an account that has no time zone takes none: ErrRefused.
func (c *Client) AddNote(ctx context.Context, note Note) (string, error) {
	switch {
	case note.Day.IsZero():
		return "", fmt.Errorf("%w: no day", ErrArgument)
	case note.Group < 0 || note.Group >= len(groupDefaults):
		return "", fmt.Errorf("%w: no group %d", ErrArgument, note.Group)
	case strings.TrimSpace(note.Text) == "":
		return "", fmt.Errorf("%w: a note with no text", ErrArgument)
	}

	var answer noteAnswer

	err := c.upload(ctx, func(current session) ([][2]string, error) {
		if current.zone == nil {
			return nil, fmt.Errorf("%w: the account has no time zone; set one in Cronometer", ErrRefused)
		}

		// The offset in force at the note's own day and time, not now's:
		// they differ across a change of the clocks.
		_, offset := time.Date(note.Day.year, note.Day.month, note.Day.day,
			note.Time.hour, note.Time.minute, note.Time.second, 0, current.zone).Zone()

		return [][2]string{
			{"noteId", "0"},
			{"day", note.Day.wire()},
			{"order", strconv.Itoa(note.Group<<groupShift | 1)},
			{"deleteExistingPhoto", "true"},
			{"noteText", note.Text},
			// A note's time is written in full, where a serving's is not.
			{"time", note.Time.String()},
			{"offset", strconv.Itoa(offset / int(time.Minute/time.Second))},
		}, nil
	}, &answer)
	if err != nil {
		return "", err
	}

	if answer.NoteID.String() == "" {
		return "", fmt.Errorf("%w: no id for the note added on %s", ErrAnswer, note.Day)
	}

	return answer.NoteID.String(), nil
}

// ChangeNote replaces the text of a note of that day. The note is read from
// the diary and sent back where it is, with what it holds beside its text.
func (c *Client) ChangeNote(ctx context.Context, day Day, noteID, text string) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: a note with no text", ErrArgument)
	}

	diary, err := c.read(ctx, day)
	if err != nil {
		return err
	}

	found, ok := diary.find(Ref{Kind: KindNote, ID: noteID})
	if !ok {
		return fmt.Errorf("%w: no note %q on %s", ErrArgument, noteID, day)
	}

	note, err := found.object()
	if err != nil {
		return err
	}

	// The day as the diary gives it, which is not as a request writes it.
	stored, place := written(note["day"]), written(note["order"])
	if stored == "" || place == "" {
		return fmt.Errorf("%w: note %s of %s has no day or no place in it", ErrAnswer, noteID, day)
	}

	fields := [][2]string{
		{"noteId", noteID},
		{"day", stored},
		{"order", place},
		{"deleteExistingPhoto", "false"},
		{"noteText", text},
	}

	// A note that has a time and an offset loses them when they are not
	// sent back.
	for _, kept := range []string{"time", "offset"} {
		if note[kept] != nil {
			fields = append(fields, [2]string{kept, written(note[kept])})
		}
	}

	var answer noteAnswer

	err = c.upload(ctx, func(session) ([][2]string, error) { return fields, nil }, &answer)
	if err != nil {
		return err
	}

	if answer.NoteID.String() != noteID {
		return fmt.Errorf("%w: the change of note %s answered %q", ErrAnswer, noteID, answer.NoteID.String())
	}

	return nil
}

// written is a value of an entry as the diary wrote it.
func written(value any) string {
	switch held := value.(type) {
	case string:
		return held
	case json.Number:
		return held.String()
	}

	return ""
}
