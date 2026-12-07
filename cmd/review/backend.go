package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// backend turns a prompt into the text of a model answer.
type backend interface {
	complete(ctx context.Context, prompt string) (string, error)
}

func newBackend(name string) (backend, error) {
	switch name {
	case "codex":
		return codex{}, nil
	case "claude":
		return claude{}, nil
	}
	return nil, fmt.Errorf("unknown model backend %q, want codex or claude", name)
}

// execWithStdin feeds prompt to the command on standard input, so the child sees end of
// input and a large prompt stays out of argv.
func execWithStdin(ctx context.Context, prompt string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(prompt)
	killGroupOnCancel(cmd)
	cmd.WaitDelay = 5 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

type codex struct{}

func (codex) complete(ctx context.Context, prompt string) (string, error) {
	dir, err := os.MkdirTemp("", "review-codex")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	last := filepath.Join(dir, "last.txt")
	if _, err := execWithStdin(ctx, prompt, "codex", "exec", "--sandbox", "read-only", "--ephemeral", "--skip-git-repo-check", "--ignore-rules", "-o", last, "-"); err != nil {
		return "", err
	}
	b, err := os.ReadFile(last)
	return string(b), err
}

type claude struct{}

func (claude) complete(ctx context.Context, prompt string) (string, error) {
	return execWithStdin(ctx, prompt, "claude", "-p", "--no-session-persistence",
		"--tools", "Read,Grep,Glob", "--allowedTools", "Read,Grep,Glob", "--strict-mcp-config",
		"--setting-sources", "user", "--settings", `{"disableAllHooks":true}`, "--add-dir", os.TempDir())
}
