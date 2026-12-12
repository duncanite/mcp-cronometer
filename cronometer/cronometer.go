// Package cronometer is a client of the API Cronometer's mobile application
// talks to: one account's diary, with its foods, its exercises, its notes
// and its biometrics, the foods it logs, those it makes, what it consumed
// of each nutrient, what it aims at, and its fasts. Cronometer publishes no API and documents none of this:
// docs/design.md says where each rule comes from, and that none was checked
// against Cronometer's servers.
//
// A Client is one account's. It keeps the session Cronometer gave it in
// memory and nowhere else, reads nothing from the environment and writes
// nothing to disk, so a program may hold as many as it has accounts.
package cronometer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// BaseURL is where the mobile application finds the API.
const BaseURL = "https://mobile.cronometer.com"

const (
	// maxAnswer bounds one answer read. A day's diary with its foods is a
	// few hundred kilobytes.
	maxAnswer = 16 << 20
	// tokenRefused is what the API says, under a 200, of a session it no
	// longer knows.
	tokenRefused = "Token Authorization failed"
	// secondFactor is what the login route says of an account that has
	// two-factor authentication on.
	secondFactor = "TOTP_CODE_REQUIRED"
	// What an answer that is no success says it is; the route a note is
	// written through has said either.
	resultFail    = "FAIL"
	resultFailure = "FAILURE"
	// resultDone is what a route that changes the account says when it
	// did, where it has nothing else to answer.
	resultDone = "SUCCESS"
	// The first protocol's bodies are JSON that the application labels as
	// text; the second's are labelled JSON.
	contentType = "Content-Type"
	textBody    = "text/plain; charset=utf-8"
	jsonBody    = "application/json; charset=utf-8"
	// sentTwice is the header by which a request says that sending it
	// twice does what sending it once does.
	sentTwice = "Idempotency-Key"
	// loginRoute is where a session is asked for.
	loginRoute = "/api/v2/login"
	// The revisions of the routes, as the application calls them.
	loginRevision = 2
	firstRevision = 1
	entryRevision = 2
	// noSecondFactor is what is said of such an account in its place.
	noSecondFactor = "the account has two-factor authentication on, which this client does not support"
)

// What the API is told of the application calling it, on every request. It
// is what the mobile application sends; which of it the API requires is not
// known, so none is changed.
const (
	appAPI     = 3
	appOS      = "Android"
	appBuild   = "2807"
	appFlavour = "free"
	appVersion = "4.48.2"
	appDevice  = "Android 14 (SDK 34), Google Pixel 6 Pro"
	appAgent   = "Dart/3.9 (dart:io)"
)

// The errors a Client hands back, to test with errors.Is. Each carries what
// Cronometer said when it said something. An error of the connection is the
// transport's own, and is none of these but under an ErrUnconfirmed.
var (
	// ErrCredentials: Cronometer refused the email and the password, or the
	// account asks for a second factor. A Client that met it sends nothing
	// more: the credentials are to be corrected, and a new Client made.
	ErrCredentials = errors.New("cronometer refused the credentials")
	// ErrRefused: any other answer that is not a success.
	ErrRefused = errors.New("cronometer refused the request")
	// ErrAnswer: the answer is not in the shape this client knows, or is
	// larger than an answer may be.
	ErrAnswer = errors.New("cronometer's answer is not in the expected shape")
	// ErrArgument: what the caller gave cannot be sent, or names nothing in
	// the account; nothing was changed.
	ErrArgument = errors.New("not a valid argument")
	// ErrUnconfirmed: a request that changes the account was sent, or may
	// have been, and nothing Cronometer answered says what became of it:
	// no answer came, or one that does not say the change was made. The
	// change may be made: what the account has is to be read before the
	// change is asked for again. It wraps the failure, which may be an
	// ErrRefused or an ErrAnswer of its own.
	ErrUnconfirmed = errors.New("cronometer did not say whether it made the change")
)

// Credentials is an account's email and password. A Credentials formatted,
// logged or marshalled as JSON shows neither.
type Credentials struct {
	Email    string
	Password string
}

// redacted is all a Credentials shows of itself.
const redacted = "cronometer credentials"

// Format keeps the credentials out of a formatted value, whatever the verb.
func (Credentials) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redacted) }

// LogValue keeps them out of a log record.
func (Credentials) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON keeps them out of JSON.
func (Credentials) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// Options shape a Client. The zero value talks to BaseURL through
// http.DefaultClient.
type Options struct {
	// BaseURL is where the API is; empty is BaseURL.
	BaseURL string
	// HTTP is the client every request goes through; nil is
	// http.DefaultClient. Its redirects are not its own: a Client follows
	// none.
	//
	// A Client sends each request once. One that reads the account and
	// changes nothing of it has an Idempotency-Key of no value in its
	// header, which is net/http's rule for a request that may be sent
	// twice and sends no header: sending it again when it failed is this
	// client's transport's to do. A request that changes the account has
	// no such key, and a transport that sent it twice could make the
	// change twice.
	HTTP *http.Client
}

// Client is one account's access to the API. Its methods may be called from
// several goroutines.
//
//nolint:recvcheck // Format alone has a value receiver, so that a Client held by value is formatted by it too
type Client struct {
	base string
	http *http.Client
	// Behind a func, not a pointer: where fmt cannot call Format, a Client
	// in another struct's unexported field, it prints through a pointer for
	// a verb it does not know, and never calls a func.
	held func() *secrets
}

// New is a client for the account the credentials are for. Nothing is sent
// until a method is called: the first logs in, and a call whose session
// Cronometer no longer knows logs in again, once.
func New(credentials Credentials, opts Options) *Client {
	state := &secrets{credentials: credentials, editing: make(chan struct{}, 1)}

	client := &Client{
		base: opts.BaseURL,
		http: opts.HTTP,
		held: func() *secrets { return state },
	}

	if client.base == "" {
		client.base = BaseURL
	}

	if client.http == nil {
		client.http = http.DefaultClient
	}

	// A redirect is answered to the caller as the refusal it is, and never
	// followed: where it leads would be sent the password, or the session.
	unfollowing := *client.http
	unfollowing.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.http = &unfollowing

	return client
}

// Format keeps what a Client holds out of a formatted value, whatever the
// verb, and whether the Client is held by value or by pointer.
func (Client) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, "cronometer client") }

// secrets is what a Client must not show: the credentials, and the session
// they bought.
type secrets struct {
	credentials Credentials

	mu      sync.Mutex
	session session
	// refused is the login's refusal, kept: the login route is rate limited
	// per account, and the same credentials would be refused again.
	refused error
	// nutrients is the account's catalogue of nutrients, read once.
	nutrients map[int64]Nutrient
	// activities is Cronometer's activities, read once.
	activities []Activity
	// metrics is what an account can measure, read once.
	metrics []Metric

	// editing is held, by what is in it, while a food is read, changed and
	// sent back: two changes of one food, each sent whole, would undo one
	// another. A channel, where a mutex would not hear a context.
	editing chan struct{}
}

// session is what a login gives.
type session struct {
	user  int64
	token string
	// zone is the account's time zone; nil when the account has none.
	zone *time.Location
}

// edit waits for its turn to change a food of the account's, one change at
// a time, or for ctx to be done; what it returns gives the turn back.
func (c *Client) edit(ctx context.Context) (func(), error) {
	held := c.held()

	select {
	case held.editing <- struct{}{}:
		return func() { <-held.editing }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for another change of the account's foods: %w", ctx.Err())
	}
}

// refusedError is an answer that is not a success: one of the package's
// errors, with what Cronometer said.
type refusedError struct {
	class error
	said  string
	// reason is Cronometer's own word for the refusal, when it gave one.
	reason string
	// status is the HTTP status the refusal came under.
	status int
	// stale is whether the refusal is of the session, which a login cures.
	stale bool
}

func (r *refusedError) Error() string { return r.class.Error() + ": " + r.said }

func (r *refusedError) Unwrap() error { return r.class }

// verdict is the part of an answer that says whether it is one.
type verdict struct {
	Result string `json:"result"`
	Error  string `json:"error"`
}

// call sends one request of the application's first protocol, a POST whose
// body carries the session, and decodes the answer into into. A session
// Cronometer no longer knows is asked for again, once. The request is sent
// as one that changes the account: nothing says it may be sent twice.
func (c *Client) call(ctx context.Context, route string, revision int, payload map[string]any, into any) error {
	return c.under(ctx, http.Header{contentType: {textBody}}, route, revision, payload, into)
}

// ask is call for a request that reads the account and changes nothing of
// it, which says so of itself: a transport that sends again a request that
// failed may send this one again.
func (c *Client) ask(ctx context.Context, route string, payload map[string]any, into any) error {
	// With no value: net/http, and a transport that goes by its rule, read
	// the header's presence, and nothing of it is sent.
	return c.under(ctx, http.Header{contentType: {textBody}, sentTwice: nil}, route, firstRevision, payload, into)
}

// under is one request of the first protocol under the session, with one
// renewal of a session Cronometer no longer knows.
func (c *Client) under(
	ctx context.Context,
	header http.Header,
	route string,
	revision int,
	payload map[string]any,
	into any,
) error {
	current, fresh, err := c.session(ctx, "")
	if err != nil {
		return err
	}

	err = c.post(ctx, header, route, revision, payload, current, into)

	var refused *refusedError
	if fresh || !errors.As(err, &refused) || !refused.stale {
		return err
	}

	if current, _, err = c.session(ctx, current.token); err != nil {
		return err
	}

	return c.post(ctx, header, route, revision, payload, current, into)
}

// session is the session to send, and whether it was asked for just now.
// One is asked for when there is none, or when the one held is spent, the
// token Cronometer has just refused.
func (c *Client) session(ctx context.Context, spent string) (session, bool, error) {
	held := c.held()

	held.mu.Lock()
	defer held.mu.Unlock()

	if held.refused != nil {
		return session{}, false, held.refused
	}

	if spent != "" && held.session.token == spent {
		held.session = session{}
	}

	if held.session.token != "" {
		return held.session, false, nil
	}

	given, err := c.login(ctx, held.credentials)
	if err != nil {
		if errors.Is(err, ErrCredentials) {
			held.refused = err
		}

		return session{}, false, err
	}

	held.session = given

	return given, true, nil
}

// granted is the login route's answer.
type granted struct {
	verdict

	ID         int64   `json:"id"`
	SessionKey string  `json:"sessionKey"`
	Timezone   *string `json:"timezone"`
}

// login asks for a session.
func (c *Client) login(ctx context.Context, credentials Credentials) (session, error) {
	const route = loginRoute

	var answer granted

	err := c.exchange(ctx, http.MethodPost, route, http.Header{contentType: {textBody}}, map[string]any{
		"email":    credentials.Email,
		"password": credentials.Password,
		// The route writes a time zone it is given into the account: null
		// leaves the account's own, and the answer has it.
		"timezone":      nil,
		"userCode":      nil,
		"build":         appVersion + " b" + appBuild + "-a",
		"device":        appDevice,
		"firebaseToken": "",
		"features": map[string]any{
			"food_search_config": `{"newSearch": true, "newSpellcheck": true}`,
			"use_gpt_autofill":   "true",
		},
		"auth":     identity(session{}),
		"lastSeen": 0,
		"config":   map[string]any{"call_version": loginRevision},
	}, &answer)

	// A refusal the route words itself, or a status that is about who asks,
	// is of these credentials; any other status is the server's trouble.
	var refused *refusedError
	if errors.As(err, &refused) && (refused.stale || refused.status == http.StatusOK) {
		refused.class, refused.stale = ErrCredentials, false

		if refused.reason == secondFactor {
			refused.said = route + ": " + noSecondFactor
		}
	}

	if err != nil {
		return session{}, err
	}

	if answer.SessionKey == "" || answer.ID == 0 {
		return session{}, &refusedError{class: ErrCredentials, said: route + ": no session in the answer"}
	}

	given := session{user: answer.ID, token: answer.SessionKey}

	if answer.Timezone != nil && *answer.Timezone != "" {
		given.zone, err = time.LoadLocation(*answer.Timezone)
		if err != nil {
			return session{}, fmt.Errorf("%w: %s: the account's time zone: %w", ErrAnswer, route, err)
		}
	}

	return given, nil
}

// identity is the block every request of the first protocol carries: the
// session, none at login, and the application.
func identity(current session) map[string]any {
	block := map[string]any{
		"userId":  nil,
		"token":   nil,
		"api":     appAPI,
		"os":      appOS,
		"build":   appBuild,
		"flavour": appFlavour,
	}

	if current.token != "" {
		block["userId"], block["token"] = current.user, current.token
	}

	return block
}

// post sends one request of the first protocol under a session, at that
// revision of the route. A payload's own config is sent with the revision.
func (c *Client) post(
	ctx context.Context,
	header http.Header,
	route string,
	revision int,
	payload map[string]any,
	current session,
	into any,
) error {
	config := map[string]any{"call_version": revision}
	if more, has := payload["config"].(map[string]any); has {
		maps.Copy(config, more)
	}

	body := maps.Clone(payload)
	if body == nil {
		body = map[string]any{}
	}

	body["config"] = config
	body["auth"] = identity(current)
	body["lastSeen"] = 0

	return c.exchange(ctx, http.MethodPost, route, header, body, into)
}

// destroy sends the one request of the application's second protocol this
// client makes: a DELETE, with the session in a header.
func (c *Client) destroy(ctx context.Context, route string, body any) error {
	current, fresh, err := c.session(ctx, "")
	if err != nil {
		return err
	}

	send := func() error {
		return c.exchange(ctx, http.MethodDelete, "/api/v3/user/"+strconv.FormatInt(current.user, 10)+route,
			http.Header{
				contentType:                {jsonBody},
				"X-Crono-Session":          {current.token},
				"X-Crono-App-Os":           {"android"},
				"X-Crono-App-Build-Number": {appBuild},
				"X-Crono-App-Version":      {appVersion},
			}, body, nil)
	}

	err = send()

	var refused *refusedError
	if fresh || !errors.As(err, &refused) || !refused.stale {
		return err
	}

	if current, _, err = c.session(ctx, current.token); err != nil {
		return err
	}

	return send()
}

// exchange sends one request whose body is JSON, under the header given,
// and decodes the answer when into is not nil.
func (c *Client) exchange(
	ctx context.Context,
	method, route string,
	header http.Header,
	body, into any,
) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("%w: the body for %s: %w", ErrArgument, route, err)
	}

	return c.send(ctx, method, route, header, raw, into)
}

// send sends one request and decodes the answer when into is not nil. The
// failure of a request that changes the account is said to be one that
// leaves the change unknown, when it is.
func (c *Client) send(ctx context.Context, method, route string, header http.Header, body []byte, into any) error {
	// Under a context that is done nothing is sent, and the failure says
	// so: the transport's would not.
	if done := ctx.Err(); done != nil {
		return &unsentError{request: method + " " + route, cause: done}
	}

	err := c.carry(ctx, method, route, header, body, into)

	// A login changes nothing of the account, and a request that may be
	// sent twice may be sent again.
	if _, twice := header[sentTwice]; twice || route == loginRoute {
		return err
	}

	return unconfirmed(err)
}

// unconfirmed is the failure of a request that changes the account, as
// ErrUnconfirmed unless it says that the change was not made: Cronometer
// answered and refused, or nothing was sent.
func unconfirmed(err error) error {
	refused, answered := errors.AsType[*refusedError](err)

	switch {
	case err == nil,
		// What the server could not do is no answer to what it did.
		answered && refused.status < http.StatusInternalServerError,
		unsent(err):
		return err
	default:
		return &unconfirmedError{cause: err}
	}
}

// unansweredf is the failure of a change that was answered, when the answer
// does not say that the change was made: it may be, as when no answer came.
func unansweredf(format string, values ...any) error {
	return &unconfirmedError{cause: fmt.Errorf("%w: %s", ErrAnswer, fmt.Sprintf(format, values...))}
}

// unconfirmedError is a failure under ErrUnconfirmed, and the failure apart
// from it: a call that then reads the account says the failure alone.
type unconfirmedError struct {
	cause error
}

func (u *unconfirmedError) Error() string { return ErrUnconfirmed.Error() + ": " + u.cause.Error() }

func (u *unconfirmedError) Unwrap() []error { return []error{ErrUnconfirmed, u.cause} }

// settled is the failure of a change by what the account says after it,
// and not by what the request was answered: under ErrUnconfirmed when the
// account could not be read, and never when it was.
func settled(err error, read bool) error {
	open, was := errors.AsType[*unconfirmedError](err)

	switch {
	case read && was:
		return open.cause
	case !read && !was:
		return &unconfirmedError{cause: err}
	default:
		return err
	}
}

// unsentError is a request that was not sent, its context being done.
type unsentError struct {
	request string
	cause   error
}

func (u *unsentError) Error() string { return u.request + " was not sent: " + u.cause.Error() }

func (u *unsentError) Unwrap() error { return u.cause }

// unsent reports the failure of a request that was not sent: its context
// was done before it, or no connection was made for it.
func unsent(err error) bool {
	if _, held := errors.AsType[*unsentError](err); held {
		return true
	}

	// Every one of the chain: through a proxy the dial's error is inside
	// another.
	for {
		failed, found := errors.AsType[*net.OpError](err)

		switch {
		case !found:
			return false
		case failed.Op == "dial":
			return true
		}

		err = failed.Err
	}
}

// carry sends one request and decodes the answer when into is not nil.
func (c *Client) carry(ctx context.Context, method, route string, header http.Header, body []byte, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+route, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %s %s: %w", ErrArgument, method, route, err)
	}

	maps.Copy(req.Header, header)
	req.Header.Set("User-Agent", appAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, route, err)
	}

	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return fmt.Errorf("%s %s: reading the answer: %w", method, route, err)
	}

	if len(raw) > maxAnswer {
		return fmt.Errorf("%w: %s %s: over %d bytes", ErrAnswer, method, route, maxAnswer)
	}

	return read(method+" "+route, resp.StatusCode, raw, into)
}

// upload sends one request of the route the application writes a note
// through, the one it uploads a diary's photos to: a form, with what the
// form is for and the session among its fields. A session Cronometer no
// longer knows is asked for again, once.
func (c *Client) upload(ctx context.Context, fields func(current session) ([][2]string, error), into any) error {
	const route = "/photoupload"

	current, fresh, err := c.session(ctx, "")
	if err != nil {
		return err
	}

	post := func() error {
		given, fieldsErr := fields(current)
		if fieldsErr != nil {
			return fieldsErr
		}

		var body bytes.Buffer

		form := multipart.NewWriter(&body)

		for _, one := range append([][2]string{{"action", "diaryImage"}, {"sessionKey", current.token}}, given...) {
			if writeErr := form.WriteField(one[0], one[1]); writeErr != nil {
				return fmt.Errorf("%w: the form for %s: %w", ErrArgument, route, writeErr)
			}
		}

		if closeErr := form.Close(); closeErr != nil {
			return fmt.Errorf("%w: the form for %s: %w", ErrArgument, route, closeErr)
		}

		return c.send(ctx, http.MethodPost, route,
			http.Header{contentType: {form.FormDataContentType()}}, body.Bytes(), into)
	}

	err = post()

	var refused *refusedError
	if fresh || !errors.As(err, &refused) || !refused.stale {
		return err
	}

	if current, _, err = c.session(ctx, current.token); err != nil {
		return err
	}

	return post()
}

// read is an answer's verdict, and its content in into when it is a
// success and into is not nil.
func read(what string, status int, raw []byte, into any) error {
	var said verdict

	// An answer that is no JSON object has no verdict; a success among
	// them fails below, where it is decoded.
	_ = json.Unmarshal(raw, &said)

	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &refusedError{
			class:  ErrRefused,
			said:   fmt.Sprintf("%s: HTTP %d", what, status),
			status: status,
			stale:  true,
		}
	case status < http.StatusOK || status >= http.StatusMultipleChoices:
		return &refusedError{
			class:  ErrRefused,
			said:   fmt.Sprintf("%s: HTTP %d %s", what, status, said.Error),
			status: status,
		}
	case said.Result == resultFail || said.Result == resultFailure:
		return &refusedError{
			class:  ErrRefused,
			said:   what + ": " + said.Error,
			reason: said.Error,
			status: status,
			stale:  said.Error == tokenRefused,
		}
	case into == nil:
		return nil
	}

	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrAnswer, what, err)
	}

	return nil
}
