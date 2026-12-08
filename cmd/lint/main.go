// Command lint runs the repository analyzers. Use: go tool lint ./...
package main

import (
	"golang.org/x/tools/go/analysis/multichecker"

	"go.majorcontext.com/tools/lint/paralleltests"
	"go.majorcontext.com/tools/lint/wallclock"
)

func main() { multichecker.Main(wallclock.Analyzer, paralleltests.Analyzer) }
