// Command mail-adapter is the adapter's program. Its one subcommand so far,
// reader-mcp, is the reader seat's MCP server.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/adapterclient"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/config"
	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/readermcp"
)

const usage = "usage: mail-adapter reader-mcp"

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Environ(), os.Stdin, os.Stdout, os.Stderr))
}

// run is the program; it returns the exit code.
func run(ctx context.Context, args, environ []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "reader-mcp" {
		return report(stderr, 2, errors.New(usage))
	}
	if err := readerMCP(ctx, environ, stdin, stdout); err != nil {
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
