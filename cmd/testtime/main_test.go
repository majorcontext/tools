package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParentWhoseSubtestsAllSkipIsNotALeaf(t *testing.T) {
	t.Parallel()
	stream := strings.Join([]string{
		`{"Action":"skip","Package":"example.com/p","Test":"TestA/one","Elapsed":0}`,
		`{"Action":"skip","Package":"example.com/p","Test":"TestA/two","Elapsed":0}`,
		`{"Action":"pass","Package":"example.com/p","Test":"TestA","Elapsed":99}`,
		`{"Action":"pass","Package":"example.com/p","Test":"TestB","Elapsed":99}`,
	}, "\n")
	rep := consume(strings.NewReader(stream), io.Discard)
	b := &budget{leaf: 10, pkgBase: 10, pkgs: map[string]float64{}}
	_, over := rep.check(b, "", false)
	if len(over) != 1 || !strings.Contains(over[0], "TestB") {
		t.Fatalf("over = %q, want only TestB", over)
	}
}

func TestPackageFailurePrintsTheOutputOfARunningTest(t *testing.T) {
	t.Parallel()
	stream := strings.Join([]string{
		`{"Action":"output","Package":"example.com/p","Test":"TestHang","Output":"panic: test timed out\n"}`,
		`{"Action":"fail","Package":"example.com/p","Elapsed":600}`,
	}, "\n")
	var out strings.Builder
	rep := consume(strings.NewReader(stream), &out)
	if !rep.failed || !strings.Contains(out.String(), "panic: test timed out") {
		t.Fatalf("failed = %v, output = %q, want the held trace printed", rep.failed, out.String())
	}
}

const baseBudget = "leaf 10\npackage default 10\ncalibrate 0.1\n"

func parse(t *testing.T, text string) (*budget, error) {
	path := filepath.Join(t.TempDir(), "b.txt")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return readBudget(path)
}

func TestBudgetFileCounts(t *testing.T) {
	t.Parallel()
	b, err := parse(t, baseBudget+"count p servers 3\ncount default servers 1\ncount q processes 0\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		pkg, name string
		want      int
	}{{"p", "servers", 3}, {"other", "servers", 1}, {"q", "processes", 0}, {"p", "schemas", 0}} {
		if got := b.countLimit(c.pkg, c.name); got != c.want {
			t.Errorf("countLimit(%s, %s) = %d, want %d", c.pkg, c.name, got, c.want)
		}
	}
	for _, bad := range []string{"count p servers", "count p servers -1", "count p servers 1.5", "count p servers 1 2"} {
		if _, err := parse(t, baseBudget+bad+"\n"); err == nil {
			t.Errorf("%q parsed, want an error", bad)
		}
	}
	if _, err := parse(t, "leaf 10\npackage default 10\n"); err == nil {
		t.Error("a budget file without calibrate parsed")
	}
}

func TestCountsOverTheLimitFailThePackage(t *testing.T) {
	t.Parallel()
	stream := strings.Join([]string{
		`{"Action":"output","Package":"example.com/p","Output":"\n"}`,
		`{"Action":"output","Package":"example.com/p","Output":"testcount {\"processes\":4,\"servers\":2}\n"}`,
		`{"Action":"pass","Package":"example.com/p","Elapsed":1}`,
	}, "\n")
	var out strings.Builder
	rep := consume(strings.NewReader(stream), &out)
	b := &budget{leaf: 10, pkgBase: 10, pkgs: map[string]float64{}, counts: map[string]map[string]int{"default": {"servers": 2, "processes": 3}}}
	_, over := rep.check(b, "", false)
	if len(over) != 1 || !strings.Contains(over[0], "counted 4 processes, limit 3") || strings.Contains(out.String(), "testcount {") {
		t.Fatalf("over = %q, output = %q, want only processes over and the count line held back", over, out.String())
	}
}

func TestFactorNeverTightensAndScalesTimeLimits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ measured, reference, allowance, want float64 }{{0.5, 0.25, 1, 2}, {0.05, 0.1, 1, 1}, {0.1, 0.1, 1, 1}, {1, 0, 1, 1}, {0.5, 0.25, 1.5, 3}, {0.05, 0.1, 2, 2}} {
		if got := factorFor(c.measured, c.reference, c.allowance); got != c.want {
			t.Errorf("factorFor(%v, %v, %v) = %v, want %v", c.measured, c.reference, c.allowance, got, c.want)
		}
	}
	b := &budget{leaf: 10, pkgBase: 10, pkgs: map[string]float64{"p": 20}, factor: 2}
	if got := b.testLimit("p", "TestX"); got != 20 {
		t.Errorf("testLimit = %v, want 20", got)
	}
	if got := b.packageLimit("other", ""); got != 20 {
		t.Errorf("default packageLimit = %v, want 20", got)
	}
	if got := b.packageLimit("p", ""); got != 40 {
		t.Errorf("packageLimit = %v, want 40", got)
	}
}

func TestParallelismIsTestSecondsOverPackageSeconds(t *testing.T) {
	t.Parallel()
	stream := strings.Join([]string{
		`{"Action":"pass","Package":"example.com/p","Test":"TestA","Elapsed":3}`,
		`{"Action":"pass","Package":"example.com/p","Test":"TestB/one","Elapsed":3}`,
		`{"Action":"pass","Package":"example.com/p","Test":"TestB","Elapsed":9}`,
		`{"Action":"pass","Package":"example.com/p","Elapsed":2}`,
	}, "\n")
	got := consume(strings.NewReader(stream), io.Discard).parallelism()
	if len(got) != 1 || got[0].tests != 6 || got[0].ratio != 3 {
		t.Fatalf("parallelism = %+v, want one package with 6 test seconds and ratio 3", got)
	}
}

func TestPackageFailurePrintsStrayOutputOfAPassedTest(t *testing.T) {
	t.Parallel()
	const p = `"Package":"example.com/p"`
	cases := map[string]struct {
		want  string
		lines []string
	}{
		"output after the pass line": {"signal: killed", []string{
			`{"Action":"output",` + p + `,"Test":"TestA","Output":"--- PASS: TestA (0.05s)\n"}`,
			`{"Action":"pass",` + p + `,"Test":"TestA","Elapsed":0.05}`,
			`{"Action":"output",` + p + `,"Test":"TestA","Output":"signal: killed\n"}`,
			`{"Action":"pass",` + p + `,"Test":"TestA","Elapsed":0.05}`,
			`{"Action":"fail",` + p + `,"Elapsed":1}`,
		}},
		"late pass without a pass line": {"panic: boom", []string{
			`{"Action":"output",` + p + `,"Test":"TestB","Output":"=== CONT  TestB\n"}`,
			`{"Action":"output",` + p + `,"Test":"TestB","Output":"panic: boom\n"}`,
			`{"Action":"pass",` + p + `,"Test":"TestB","Elapsed":0.2}`,
			`{"Action":"fail",` + p + `,"Elapsed":1}`,
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			consume(strings.NewReader(strings.Join(c.lines, "\n")), &out)
			if !strings.Contains(out.String(), c.want) {
				t.Fatalf("output = %q, want %q printed", out.String(), c.want)
			}
		})
	}
}

func TestPassedPackageDropsTheOutputOfPassedTests(t *testing.T) {
	t.Parallel()
	const p = `"Package":"example.com/p"`
	stream := strings.Join([]string{
		`{"Action":"output",` + p + `,"Test":"TestA","Output":"=== CONT  TestA\n"}`,
		`{"Action":"pass",` + p + `,"Test":"TestA","Elapsed":0.2}`,
		`{"Action":"pass",` + p + `,"Elapsed":1}`,
	}, "\n")
	var out strings.Builder
	consume(strings.NewReader(stream), &out)
	if out.Len() != 0 {
		t.Fatalf("output = %q, want none", out.String())
	}
}

func TestTimeWarnTurnsOnlyATimeOverItsLimitIntoAWarning(t *testing.T) {
	t.Parallel()
	stream := strings.Join([]string{
		`{"Action":"output","Package":"example.com/p","Output":"testcount {\"servers\":2}\n"}`,
		`{"Action":"pass","Package":"example.com/p","Test":"TestSlow","Elapsed":11}`,
		`{"Action":"pass","Package":"example.com/p","Elapsed":12}`,
	}, "\n")
	rep := consume(strings.NewReader(stream), io.Discard)
	b := &budget{leaf: 10, pkgBase: 10, pkgs: map[string]float64{}, counts: map[string]map[string]int{"default": {"servers": 1}}}
	if warned, over := rep.check(b, "", false); len(warned) != 0 || len(over) != 3 {
		t.Fatalf("without the flag: warned = %q, over = %q, want 3 lines over", warned, over)
	}
	warned, over := rep.check(b, "", true)
	if len(warned) != 2 || len(over) != 1 || !strings.Contains(over[0], "counted 2 servers") {
		t.Fatalf("warned = %q, over = %q, want the 2 times warned and the count over", warned, over)
	}
	if text := summary("", rep, warned, over); !strings.Contains(text, "Warning, over budget: "+warned[0]) || !strings.Contains(text, "\nOver budget: "+over[0]) {
		t.Fatalf("summary = %q, want the warning and the count", text)
	}
}
