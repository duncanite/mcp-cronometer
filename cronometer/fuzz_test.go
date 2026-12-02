package cronometer_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"testing"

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

		_, err := client.Diary(t.Context(), today)
		if err != nil && !classed(err) {
			t.Fatalf("HTTP %d %q: %v", status, answer, err)
		}

		if err = client.Remove(
			t.Context(),
			today,
			cronometer.Ref{Kind: cronometer.KindServing, ID: "1"},
		); err != nil &&
			!classed(err) {
			t.Fatalf("HTTP %d %q: %v", status, answer, err)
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
