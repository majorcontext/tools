package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type finding struct {
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Summary  string `json:"summary"`
	Body     string `json:"body"`
}

const defaultPrompt = `Review the unified diff in the file %s for correctness bugs, regressions and contract violations. The current directory is the checkout at the head of the diff; read files there for context. Change nothing.

Severity: P0 data loss or security hole, P1 certain bug or regression, P2 likely bug or contract violation, P3 minor issue.

Answer with one JSON object and no other text, in this form:
{"findings":[{"severity":"P0|P1|P2|P3","path":"file path","line":1,"summary":"one line","body":"full explanation"}]}
Answer {"findings":[]} when the diff has no problem.
`

func review(ctx context.Context, b backend, diff []byte, extra string) ([]finding, error) {
	dir, err := os.MkdirTemp("", "review")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "change.diff")
	if err := os.WriteFile(file, diff, 0o600); err != nil {
		return nil, err
	}
	prompt := fmt.Sprintf(defaultPrompt, file)
	if extra != "" {
		prompt += "\nAdditional review instructions:\n" + extra
	}
	answer, err := b.complete(ctx, prompt)
	if err != nil {
		return nil, err
	}
	return parse(answer)
}

func parse(answer string) ([]finding, error) {
	answer = strings.TrimSpace(answer)
	answer = strings.TrimSuffix(strings.TrimPrefix(answer, "```json"), "```")
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(answer)))
	dec.DisallowUnknownFields()
	var out struct {
		Findings *[]finding `json:"findings"`
	}
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("model answer is not the expected JSON: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("model answer holds more than one JSON value")
	}
	if out.Findings == nil {
		return nil, errors.New("model answer has no findings array")
	}
	findings := *out.Findings
	for i := range findings {
		f := &findings[i]
		if !slices.Contains([]string{"P0", "P1", "P2", "P3"}, f.Severity) || f.Summary == "" || f.Path == "" {
			return nil, fmt.Errorf("model finding %d has a bad severity, path or summary", i)
		}
		f.Summary = oneLine(f.Summary)
		f.Path = oneLine(f.Path)
	}
	slices.SortStableFunc(findings, func(a, b finding) int {
		return cmpAll(strings.Compare(a.Severity, b.Severity), strings.Compare(a.Path, b.Path), a.Line-b.Line)
	})
	return findings, nil
}

func cmpAll(cs ...int) int {
	for _, c := range cs {
		if c != 0 {
			return c
		}
	}
	return 0
}

func oneLine(s string) string {
	return string(bytes.Join(bytes.Fields([]byte(s)), []byte(" ")))
}
