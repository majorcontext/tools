package main

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

type fake struct {
	answer string
	err    error
	calls  int
	prompt string
}

func (f *fake) complete(_ context.Context, prompt string) (string, error) {
	f.calls++
	f.prompt = prompt
	return f.answer, f.err
}

func TestRun(t *testing.T) {
	t.Parallel()
	const diff = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n"
	cases := []struct {
		name, stdin, answer string
		err                 error
		code, calls         int
		stdout              string
	}{
		{"empty stdin", "", "", nil, 0, 0, ""},
		{"clean", diff, `{"findings":[]}`, nil, 0, 1, ""},
		{"P1 and P3 sorted", diff, `{"findings":[
			{"severity":"P3","path":"a.go","line":9,"summary":"nit"},
			{"severity":"P1","path":"b.go","line":2,"summary":"nil\tderef"}]}`, nil, 1, 1,
			"P1\tb.go:2\tnil deref\nP3\ta.go:9\tnit\n"},
		{"only P3", diff, `{"findings":[{"severity":"P3","path":"a.go","line":1,"summary":"nit"}]}`, nil, 0, 1, "P3\ta.go:1\tnit\n"},
		{"malformed", diff, `not json`, nil, 2, 1, ""},
		{"bad severity", diff, `{"findings":[{"severity":"P7","path":"a.go","line":1,"summary":"x"}]}`, nil, 2, 1, ""},
		{"null", diff, `null`, nil, 2, 1, ""},
		{"empty object", diff, `{}`, nil, 2, 1, ""},
		{"null findings", diff, `{"findings":null}`, nil, 2, 1, ""},
		{"trailing garbage", diff, `{"findings":[]} oops`, nil, 2, 1, ""},
		{"backend error", diff, "", errors.New("boom"), 2, 1, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := &fake{answer: c.answer, err: c.err}
			var out, errb bytes.Buffer
			code := run(context.Background(), nil, strings.NewReader(c.stdin), &out, &errb, func(string) (backend, error) { return f, nil })
			if code != c.code || out.String() != c.stdout || f.calls != c.calls {
				t.Errorf("code %d out %q calls %d, want %d %q %d (stderr %q)", code, out.String(), f.calls, c.code, c.stdout, c.calls, errb.String())
			}
		})
	}
}

func TestVerboseBodiesGoToStderr(t *testing.T) {
	t.Parallel()
	f := &fake{answer: `{"findings":[{"severity":"P2","path":"a.go","line":1,"summary":"s","body":"long reason"}]}`}
	var out, errb bytes.Buffer
	run(context.Background(), []string{"-v"}, strings.NewReader("diff --git a/a.go b/a.go\n"), &out, &errb, func(string) (backend, error) { return f, nil })
	if strings.Contains(out.String(), "long reason") || strings.Contains(errb.String(), "\ts\n") || strings.Count(errb.String(), " s\n") != 0 || !strings.Contains(errb.String(), "long reason") {
		t.Errorf("stdout %q stderr %q", out.String(), errb.String())
	}
}

func TestTimeoutKillsGrandchildHoldingPipes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("process groups are unix only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := execWithStdin(ctx, "", "sh", "-c", "sleep 60 & sleep 60"); err == nil {
		t.Error("no error after the deadline")
	}
	if time.Since(start) > 4*time.Second {
		t.Error("a grandchild held the pipes past the deadline")
	}
}

func TestInterruptExitsTwo(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := backendFunc(func(ctx context.Context, _ string) (string, error) { return "", ctx.Err() })
	var out, errb bytes.Buffer
	code := run(ctx, nil, strings.NewReader("diff --git a/a b/a\n"), &out, &errb, func(string) (backend, error) { return b, nil })
	if code != 2 || out.Len() != 0 {
		t.Errorf("code %d stdout %q", code, out.String())
	}
}

type backendFunc func(context.Context, string) (string, error)

func (f backendFunc) complete(ctx context.Context, p string) (string, error) { return f(ctx, p) }
