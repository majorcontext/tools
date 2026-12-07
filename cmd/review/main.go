// Command review reads a unified diff on standard input, asks a model to
// review it, and prints one finding per line:
//
//	P<n> TAB path:line TAB summary
//
// Findings sort by severity, then path, then line. The working directory
// should hold the checkout at the head of the diff, so the model can read
// files for context. With -v, the full body of each finding goes to standard
// error. Exit status: 0 no P0 to P2 finding, 1 at least one, 2 failure.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, newBackend))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, open func(name string) (backend, error)) int {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	model := fs.String("m", "codex", "model backend: codex or claude")
	extra := fs.String("p", "", "file of extra review instructions")
	verbose := fs.Bool("v", false, "print the full body of each finding to standard error")
	timeout := fs.Duration("t", 15*time.Minute, "time limit for the model")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "review:", err)
		return 2
	}
	diff, err := io.ReadAll(stdin)
	if err != nil {
		return fail(err)
	}
	if len(strings.TrimSpace(string(diff))) == 0 {
		return 0
	}
	var instructions []byte
	if *extra != "" {
		if instructions, err = os.ReadFile(*extra); err != nil {
			return fail(err)
		}
	}
	b, err := open(*model)
	if err != nil {
		return fail(err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	findings, err := review(ctx, b, diff, string(instructions))
	if err != nil {
		return fail(err)
	}
	code := 0
	for _, f := range findings {
		fmt.Fprintf(stdout, "%s\t%s:%d\t%s\n", f.Severity, f.Path, f.Line, f.Summary)
		if *verbose && f.Body != "" {
			fmt.Fprintf(stderr, "%s %s:%d\n%s\n\n", f.Severity, f.Path, f.Line, f.Body)
		}
		if f.Severity != "P3" {
			code = 1
		}
	}
	return code
}
