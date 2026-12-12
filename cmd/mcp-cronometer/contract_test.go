package main_test

// The contract, from the command's documentation and the extension's
// manifest (extension/manifest.json), which is how Claude Desktop starts it:
//
//   - -version prints the version and exits 0.
//   - The account is the environment's, under the names the manifest gives
//     the settings' values to; without it the command exits 2 and says which
//     variables it wants, on standard error.
//   - A telemetry endpoint that is no https URL exits 2; none is no
//     telemetry.
//   - Given an account, it serves MCP on its standard input and output, the
//     tools the manifest lists and no other, and exits 0 when its standard
//     input closes.
//   - A request that could not be sent is sent again, by go-xhttp's retry
//     (docs/design.md, "A read that failed is sent again").
//
// The command is the test binary, run a second time: TestMain runs main in
// a process that has childMode in its environment.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	command "github.com/duncanite/mcp-cronometer/cmd/mcp-cronometer"
)

const childMode = "MCP_CRONOMETER_TEST_RUNS_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(childMode) != "" {
		command.Entry()

		return
	}

	// Go's coverage runtime has every process of a binary rename one file
	// as it exits, which fails on Windows when two exit together: one child
	// alone first leaves the file there for the others.
	if testing.CoverMode() != "" {
		_ = child(context.Background(), nil, "-version").Run()
	}

	m.Run()
}

// child is the command, to be started with those variables and no other of
// its own.
func child(ctx context.Context, environment map[string]string, arguments ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], arguments...)

	cmd.Env = append(os.Environ(), childMode+"=1")

	for name, value := range environment {
		cmd.Env = append(cmd.Env, name+"="+value)
	}

	return cmd
}

// The manifest, as much as the tests read of it.
type (
	started struct {
		Env map[string]string `json:"env"`
	}

	server struct {
		Started started `json:"mcp_config"` //nolint:tagliatelle // the manifest format's name
	}

	tool struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}

	setting struct {
		Required  bool `json:"required"`
		Sensitive bool `json:"sensitive"`
	}

	manifest struct {
		Server   server             `json:"server"`
		Tools    []tool             `json:"tools"`
		Settings map[string]setting `json:"user_config"` //nolint:tagliatelle // the manifest format's name
	}
)

// settings is the manifest, and the environment Claude Desktop starts the
// command with once it has put those values in the settings' places.
func settings(t *testing.T, values map[string]string) (manifest, map[string]string) {
	t.Helper()

	raw, err := os.ReadFile("../../extension/manifest.json")
	if err != nil {
		t.Fatal(err)
	}

	var read manifest
	if err = json.Unmarshal(raw, &read); err != nil {
		t.Fatal(err)
	}

	environment := map[string]string{}

	for name, value := range read.Server.Started.Env {
		for setting, given := range values {
			value = strings.ReplaceAll(value, "${user_config."+setting+"}", given)
		}

		environment[name] = value
	}

	return read, environment
}

func account() map[string]string {
	return map[string]string{"email": "owner@example.com", "password": "a password", "telemetry_endpoint": ""}
}

// TestVersion: -version prints the version, alone, and exits 0.
func TestVersion(t *testing.T) {
	t.Parallel()

	out, err := child(t.Context(), nil, "-version").Output()
	if err != nil || string(out) != "dev\n" {
		t.Fatalf("-version: %q, %v", out, err)
	}
}

// TestNoAccount: without the email or the password the command exits 2,
// names the variables on standard error, and writes nothing to standard
// output, which is the protocol's.
func TestNoAccount(t *testing.T) {
	t.Parallel()

	for _, missing := range []string{"email", "password"} {
		values := account()
		values[missing] = ""

		_, environment := settings(t, values)

		var stdout, stderr bytes.Buffer

		cmd := child(t.Context(), environment)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr

		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Fatalf("no %s: %v", missing, err)
		}

		if stdout.Len() != 0 || !strings.Contains(stderr.String(), "CRONOMETER_EMAIL") ||
			!strings.Contains(
				stderr.String(),
				"CRONOMETER_PASSWORD",
			) || strings.Contains(stderr.String(), "a password") {
			t.Fatalf("no %s: stdout %q, stderr %q", missing, stdout.String(), stderr.String())
		}
	}
}

// TestTelemetryEndpoint: an endpoint that is no https URL exits 2, and
// names the variable.
func TestTelemetryEndpoint(t *testing.T) {
	t.Parallel()

	for _, endpoint := range []string{"http://collector.example:4318", "collector.example", "://", "${user_config.unset}"} {
		values := account()
		values["telemetry_endpoint"] = endpoint

		_, environment := settings(t, values)

		var stderr bytes.Buffer

		cmd := child(t.Context(), environment)
		cmd.Stderr = &stderr

		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 2 ||
			!strings.Contains(stderr.String(), "MCP_CRONOMETER_OTLP_ENDPOINT") {
			t.Fatalf("%q: %v, stderr %q", endpoint, err, stderr.String())
		}
	}
}

// TestServes: started as the manifest starts it, the command serves the
// tools the manifest lists, described as the manifest describes them, and
// exits 0 when its standard input closes.
func TestServes(t *testing.T) {
	t.Parallel()

	read, environment := settings(t, account())

	for name, asked := range read.Settings {
		if asked.Sensitive != (name == "password") || asked.Required != (name != "telemetry_endpoint") {
			t.Errorf("the setting %s: %+v", name, asked)
		}
	}

	cmd := child(t.Context(), environment)

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).
		Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}

	served := session.InitializeResult()

	// Tools that do not change, and nothing else: no logs through the
	// protocol among it.
	capabilities, err := json.Marshal(served.Capabilities)
	if err != nil || string(capabilities) != `{"tools":{}}` ||
		served.ServerInfo.Name != "mcp-cronometer" || served.ServerInfo.Version != "dev" {
		t.Fatalf("the server says of itself: %+v %s (%v)", served.ServerInfo, capabilities, err)
	}

	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	got, want := map[string]string{}, map[string]string{}

	for _, tool := range listed.Tools {
		got[tool.Name] = tool.Description
	}

	for _, tool := range read.Tools {
		want[tool.Name] = tool.Description
	}

	if fmt.Sprint(got) != fmt.Sprint(want) || len(got) == 0 {
		t.Fatalf("the command serves %v, and the manifest lists %v", got, want)
	}

	// Close closes the command's standard input and waits for it.
	if err = session.Close(); err != nil {
		t.Fatalf("the command, once its standard input closed: %v", err)
	}

	if state := cmd.ProcessState; state == nil || state.ExitCode() != 0 {
		t.Fatalf("the command exited %v", state)
	}
}

// refusing is a loopback address that refuses connections until the test
// ends: the near end of a connection the test keeps open, which the system
// gives to nobody that asks for any port. A port listened at and given back
// is not one: a test server of the same run is handed it, and answers. The
// near end is bound before it connects: Linux gives a port taken in
// connecting to another connection as well, the command's to that very port
// included, which would then be connected to itself.
func refusing(t *testing.T) string {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	dialer := &net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}}

	held, err := dialer.DialContext(t.Context(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = held.Close() })

	return held.LocalAddr().String()
}

// TestSendsAgain: a request that found no connection is sent again, three
// times, after waits that double from half a second and are drawn within a
// quarter of that; then the tool answers that it failed. The command is
// given a proxy at an address where nothing listens: it reaches nothing
// else.
func TestSendsAgain(t *testing.T) {
	t.Parallel()

	nowhere := "http://" + refusing(t)

	_, environment := settings(t, account())
	maps.Copy(environment, map[string]string{
		"HTTPS_PROXY": nowhere, "https_proxy": nowhere, "NO_PROXY": "", "no_proxy": "",
	})

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).
		Connect(t.Context(), &mcp.CommandTransport{Command: child(t.Context(), environment)}, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() })

	began := time.Now()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "diary", Arguments: map[string]any{"date": "2026-03-07"},
	})
	if err != nil || !result.IsError {
		t.Fatalf("a tool that reached nothing: %v %+v", err, result)
	}

	// Three waits of a half, one and two seconds, each three quarters of
	// that at the least. The most is of a machine that takes its time to
	// find a port closed, and far under what thirty retries would take.
	const least, most = 2625 * time.Millisecond, 45 * time.Second

	if took := time.Since(began); took < least || took > most {
		t.Fatalf("the tool answered after %s, want between %s and %s: %+v", took, least, most, result.Content[0])
	}
}
