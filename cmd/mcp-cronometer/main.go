// Command mcp-cronometer is an MCP server for one Cronometer account, over
// its standard input and output: the program an application such as Claude
// Desktop starts for its user.
//
// The account comes from the environment, CRONOMETER_EMAIL and
// CRONOMETER_PASSWORD, and from nowhere else. MCP_CRONOMETER_OTLP_ENDPOINT,
// when set, is the https base URL of an OTLP/HTTP receiver the program's
// logs and crash reports are sent to: which tool was called, how the call
// ended and how long it took, and nothing of the account's data.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the account's time zone is read by name, where there may be no zone database

	"github.com/forkcloser/go-telemetry"
	"github.com/forkcloser/go-xhttp"
	"github.com/forkcloser/go-xhttp/retry"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/duncanite/mcp-cronometer/cronometer"
	"github.com/duncanite/mcp-cronometer/internal/tools"
)

const (
	name         = "mcp-cronometer"
	envEmail     = "CRONOMETER_EMAIL"
	envPassword  = "CRONOMETER_PASSWORD" // #nosec G101 -- the variable's name, not a password
	envTelemetry = "MCP_CRONOMETER_OTLP_ENDPOINT"
	// flush is how long the last logs are given to leave.
	flush = 5 * time.Second
	// exitUsage is the status of a program that was not told what it needs.
	exitUsage = 2
	// A person waits on a tool's answer: a request that may be sent again
	// is, three times at most over some four seconds, and a host that asks
	// for a longer wait than longestWait is answered for as it is.
	retries     = 3
	longestWait = 5 * time.Second
)

// version is set by the build.
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")

	flag.Parse()

	if *showVersion {
		fmt.Fprintln(os.Stdout, version)

		return
	}

	// The endpoint is the operator's, any receiver: its transport's zero
	// value reaches next to none of them (docs/design.md).
	observing := telemetry.Config{
		Endpoint:  os.Getenv(envTelemetry),
		Transport: xhttp.Config{TLS: xhttp.AnyHybrid, Certificates: xhttp.AnyKeys},
		Service:   name,
		Version:   version,
	}

	// Watch and New panic on an endpoint they cannot send to.
	if endpoint, err := url.Parse(
		observing.Endpoint,
	); err != nil ||
		observing.Endpoint != "" && endpoint.Scheme != "https" {
		slog.Error("the telemetry endpoint is not an https URL", slog.String("variable", envTelemetry))
		os.Exit(exitUsage)
	}

	// Watch starts this program a second time, and which of the two goes
	// on from here is its to say: nothing of the account is read before it.
	telemetry.Watch(observing)

	os.Exit(run(observing))
}

func run(observing telemetry.Config) int {
	exporter := telemetry.New(observing)

	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), flush)
		defer cancel()

		_ = exporter.Shutdown(ctx)
	}()

	// Standard output is the protocol's: the logs go to standard error.
	slog.SetDefault(slog.New(slog.NewMultiHandler(
		slog.NewTextHandler(os.Stderr, nil),
		exporter.Handler(&telemetry.HandlerOptions{}),
	)))

	credentials := cronometer.Credentials{Email: os.Getenv(envEmail), Password: os.Getenv(envPassword)}
	if credentials.Email == "" || credentials.Password == "" {
		slog.Error("no account: the email or the password is not set",
			slog.String("email", envEmail), slog.String("password", envPassword))

		return exitUsage
	}

	// AnyKeys: every certificate of the host's chain has an RSA key of 2048
	// bits, which no other level takes (docs/design.md).
	carrier := xhttp.NewClient(xhttp.Config{TLS: xhttp.HybridP384, Certificates: xhttp.AnyKeys})
	// Which request is sent again is the client's to say, request by
	// request: a write that is sent twice is made twice.
	carrier.Transport = retry.NewTransport(carrier.Transport, retry.Options{Retries: retries, MaxBackoff: longestWait})

	client := cronometer.New(credentials, cronometer.Options{HTTP: carrier})

	server := mcp.NewServer(
		&mcp.Implementation{Name: name, Title: "Cronometer", Version: version},
		// The tools are the same from start to end, and the server sends no
		// logs through the protocol: neither is announced.
		&mcp.ServerOptions{
			Instructions: tools.Instructions,
			Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
		},
	)
	tools.Add(server, client)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.InfoContext(ctx, "serving", slog.String("version", version))

	// The application ends the program by closing its standard input.
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, io.EOF) &&
		!errors.Is(err, context.Canceled) {
		slog.ErrorContext(ctx, "the server stopped", slog.Any("error", err))

		return 1
	}

	return 0
}
