// Command mail-adapter is the adapter's program. reader-mcp is the reader seat's MCP
// server; serve is the host service the reader calls; fetch makes one pass over the
// mailbox and post puts the waiting answers in the bus room, each run on a timer
// beside serve.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/adapterclient"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/config"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/readermcp"
)

const usage = "usage: mail-adapter reader-mcp | serve | fetch | post | version"

// version is the release's tag, set by the release build.
var version = "unreleased"

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Environ(), os.Stdin, os.Stdout, os.Stderr))
}

// run is the program; it returns the exit code.
func run(ctx context.Context, args, environ []string, stdin io.Reader, stdout, stderr io.Writer) int {
	command := ""
	if len(args) == 1 {
		command = args[0]
	}
	var err error
	switch command {
	case "reader-mcp":
		err = readerMCP(ctx, environ, stdin, stdout)
	case "serve":
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		// A failure to log a failure has nowhere to go; the exit code stays as it is.
		err = serve(ctx, environ, func(problem error) { report(stderr, 1, problem) }, func() {})
	case "fetch":
		err = fetchMail(ctx, environ, stdout)
	case "post":
		err = postAnswers(ctx, environ, stdout)
	case "version":
		_, err = fmt.Fprintln(stdout, version)
	default:
		return report(stderr, 2, errors.New(usage))
	}
	if err != nil {
		return report(stderr, 1, err)
	}
	return 0
}

// report writes the error and returns code, or 1 when even that could not be written.
func report(stderr io.Writer, code int, problem error) int {
	if _, err := fmt.Fprintln(stderr, problem); err != nil {
		return 1
	}
	return code
}

func readerMCP(ctx context.Context, environ []string, stdin io.Reader, stdout io.Writer) error {
	settings, err := config.LoadReader(environ)
	if err != nil {
		return err
	}
	client, err := adapterclient.New(settings.Socket, settings.Token.Reveal())
	if err != nil {
		return err
	}
	return readermcp.New(client, rand.Reader).Serve(ctx, stdin, stdout)
}
