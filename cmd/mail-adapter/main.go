// Command mail-adapter is the adapter's program. Its one subcommand so far,
// reader-mcp, is the reader seat's MCP server.
package main

import (
	"context"
	"io"
	"os"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Environ(), os.Stdin, os.Stdout, os.Stderr))
}

// run is the program; it returns the exit code.
func run(_ context.Context, _, _ []string, _ io.Reader, _, _ io.Writer) int { return 0 }
