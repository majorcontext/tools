package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestFind(t *testing.T) {
	t.Parallel()
	terms := parseTerms("Foo\nbar-baz\n198.51.\n\n")
	cases := []struct {
		line string
		want []string
	}{
		{"a FOO here", []string{"foo"}},
		{"food, foo_x, xfoo", []string{"foo"}},
		{"foobar and infoo", nil},
		{"use Bar-Baz now", []string{"bar-baz"}},
		{"addr 198.51.0.1", []string{"198.51."}},
		{"foo foo", []string{"foo"}},
	}
	for _, c := range cases {
		if got := find(c.line, terms); !reflect.DeepEqual(got, c.want) {
			t.Errorf("find(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

func TestRunEmptyList(t *testing.T) {
	t.Parallel()
	if _, err := run("", true); err == nil {
		t.Error("empty list passed in CI")
	}
	if _, err := run(" \n", false); err != nil {
		t.Errorf("empty list failed outside CI: %v", err)
	}
}

func TestScanAllow(t *testing.T) {
	t.Parallel()
	terms := parseTerms("box")
	text := []byte("a\nbuild box drawing\nb")
	allowed := parseAllow("\n" + strings.ToUpper(lineHash("x/y.rs", "build box drawing")) + "\n")
	if got := scan("x/y.rs", text, terms, allowed); len(got) != 0 {
		t.Errorf("an allowed line was reported: %v", got)
	}
	if got := scan("x/z.rs", text, terms, allowed); len(got) != 1 || got[0].line != 2 {
		t.Errorf("the same line in another file was not reported once at line 2: %v", got)
	}
	edited := []byte("a\nbuild box drawing!\nb")
	got := scan("x/y.rs", edited, terms, allowed)
	if len(got) != 1 || got[0].hash != lineHash("x/y.rs", "build box drawing!") {
		t.Errorf("an edited line was not reported with its hash: %v", got)
	}
	commit := "commit 0123456789ab"
	allowed = parseAllow(lineHash(commit, "build box drawing"))
	if got := scan(commit, text, terms, allowed); len(got) != 0 {
		t.Errorf("an allowed commit line was reported: %v", got)
	}
	got = scan(commit, edited, terms, allowed)
	if len(got) != 1 || got[0].hash != lineHash(commit, "build box drawing!") {
		t.Errorf("an edited commit line was not reported with its hash: %v", got)
	}
}
