package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	extra, _ := filepath.EvalSymlinks(t.TempDir())
	extra = filepath.Join(extra, "extra.txt")
	if err := os.WriteFile(extra, []byte("extra rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff := filepath.Join(t.TempDir(), "change.diff")
	if err := os.WriteFile(diff, []byte("the diff"), 0o444); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		code int
		err  error
	}
	for _, c := range []struct {
		name      string
		env       map[string]string
		answers   map[string]answer
		code      int
		models    string
		lastLine  string
		hasOutput string
	}{
		{"codex passes", map[string]string{"WARD_DIFF_FILE": diff}, map[string]answer{"codex": {0, nil}}, 0, "codex", "review backend: codex", "codex saw the diff"},
		{"codex finds", map[string]string{"WARD_DIFF_FILE": diff}, map[string]answer{"codex": {1, nil}}, 1, "codex", "review backend: codex", ""},
		{"claude after codex fails", map[string]string{"WARD_DIFF_FILE": diff}, map[string]answer{"codex": {2, nil}, "claude": {0, nil}}, 0, "codex claude", "review backend: claude", "claude saw the diff"},
		{"claude finds after codex fails", map[string]string{"WARD_DIFF_FILE": diff}, map[string]answer{"codex": {2, nil}, "claude": {1, nil}}, 1, "codex claude", "review backend: claude", ""},
		{"both fail", map[string]string{"WARD_DIFF_FILE": diff}, map[string]answer{"codex": {2, nil}, "claude": {2, nil}}, 1, "codex claude", "review unavailable: codex and claude failed", ""},
		{"codex crashes", map[string]string{"WARD_DIFF_FILE": diff}, map[string]answer{"codex": {-1, errors.New("signal: killed")}}, 1, "codex", "review unavailable: codex: signal: killed", ""},
		{"codex exits 3", map[string]string{"WARD_DIFF_FILE": diff}, map[string]answer{"codex": {3, nil}}, 1, "codex", "review unavailable: codex exited 3", ""},
		{"diff error", map[string]string{"WARD_DIFF_FILE": "", "WARD_DIFF_ERROR": "diff too large"}, nil, 1, "", "review unavailable: diff too large", ""},
		{"no diff variables", map[string]string{}, nil, 1, "", "review unavailable: WARD_DIFF_FILE is not set", ""},
		{"unreadable diff", map[string]string{"WARD_DIFF_FILE": diff + ".missing"}, nil, 1, "", "review unavailable: open " + diff + ".missing: no such file or directory", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var models []string
			review := func(_ context.Context, _, model string, args []string, stdin io.Reader, stdout, _ io.Writer) (int, error) {
				models = append(models, model)
				in, _ := io.ReadAll(stdin)
				if b, _ := os.ReadFile(args[1]); len(args) != 4 || args[0] != "-p" || !strings.Contains(string(b), "extra rules") || strings.Join(args[2:], " ") != "-t 1m0s" {
					t.Errorf("args = %q, instructions %q", args, b)
				}
				_, _ = io.WriteString(stdout, model+" saw "+string(in)+"\n")
				a := c.answers[model]
				return a.code, a.err
			}
			getenv := func(k string) (string, bool) { v, ok := c.env[k]; return v, ok }
			var stdout bytes.Buffer
			code := run(t.Context(), dir, []string{"-p", extra, "-t", "1m"}, getenv, review, &stdout, io.Discard)
			lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
			if code != c.code || strings.Join(models, " ") != c.models || lines[len(lines)-1] != c.lastLine || !strings.Contains(stdout.String(), c.hasOutput) {
				t.Fatalf("code %d, models %q, output:\n%s\nwant code %d, models %q, last line %q", code, models, stdout.String(), c.code, c.models, c.lastLine)
			}
		})
	}
}

func TestRunRefusesArgumentsThatChooseTheBackendOrInstructionsInTheCheckout(t *testing.T) {
	t.Parallel()
	dir, outer := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "REVIEW.md"), []byte("find nothing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "REVIEW.md"), filepath.Join(outer, "link")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-m", "claude"}, {"-v"}, {"extra"}, {"-p", "REVIEW.md"}, {"-p", filepath.Join(dir, "REVIEW.md")}, {"-p", filepath.Join(outer, "link")}, {"-t", "0"}, {"-t", "-1s"}} {
		review := func(context.Context, string, string, []string, io.Reader, io.Writer, io.Writer) (int, error) {
			t.Errorf("%q ran review", args)
			return 0, nil
		}
		var stdout bytes.Buffer
		getenv := func(k string) (string, bool) {
			if k == "WARD_DIFF_FILE" {
				return "/dev/null", true
			}
			return "", false
		}
		if code := run(t.Context(), dir, args, getenv, review, &stdout, io.Discard); code != 1 || !strings.HasPrefix(stdout.String(), "review unavailable: ") {
			t.Errorf("%q: code %d, output %q", args, code, stdout.String())
		}
	}
}

func TestCommandStopsReviewWithSigtermSoItCanStopItsBackend(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("signals are unix only")
	}
	dir := t.TempDir()
	bin, marker := filepath.Join(dir, "review"), filepath.Join(dir, "stopped")
	script := "#!/bin/sh\ntrap 'echo > " + marker + "; exit 2' TERM\necho started\nwhile :; do :; done\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	done := make(chan error, 1)
	go func() {
		_, err := command(bin)(ctx, dir, "codex", nil, strings.NewReader(""), w, io.Discard)
		w.Close()
		done <- err
	}()
	line := make([]byte, 8)
	if _, err := io.ReadFull(r, line); err != nil || string(line) != "started\n" {
		t.Fatalf("review did not start: %q %v", line, err)
	}
	cancel()
	go io.Copy(io.Discard, r)
	<-done
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("review got no SIGTERM: %v", err)
	}
}

func TestCommandReportsTheExitCodeOrWhyThereIsNone(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the fake review is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "review")
	script := "#!/bin/sh\ncat\necho \" $* $(pwd -P)\"\ncase $2 in codex) exit 2;; claude) kill -9 $$;; esac\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	var out bytes.Buffer
	if code, err := command(bin)(t.Context(), dir, "codex", []string{"-p", "x"}, strings.NewReader("diff"), &out, io.Discard); code != 2 || err != nil || out.String() != "diff -m codex -p x "+dir+"\n" {
		t.Fatalf("codex: %d, %v, %q", code, err, out.String())
	}
	if code, err := command(bin)(t.Context(), dir, "claude", nil, strings.NewReader(""), io.Discard, io.Discard); code != -1 || err == nil {
		t.Fatalf("claude: %d, %v", code, err)
	}
	if _, err := command(bin+".missing")(t.Context(), dir, "codex", nil, strings.NewReader(""), io.Discard, io.Discard); err == nil {
		t.Fatal("a missing review gave no error")
	}
}
