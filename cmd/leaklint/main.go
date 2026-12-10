// Command leaklint fails when a tracked file or a commit message holds a term
// of the denylist. The denylist comes from the environment variable
// LEAK_DENYLIST, one term per line. The repository never holds the list.
//
// The file .leakallow lists, one lowercase sha256 in hex per line, the hash of
// the text that leaklint prints for the place (a file path, or "commit " and 12
// hex digits of the sha), a NUL byte and the exact text of a line. A hit on a
// listed line is skipped. Each hit of a file or a commit message prints the
// hash that allows it.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

const allowFile = ".leakallow"

type hit struct {
	where string
	line  int
	term  string
	hash  string
}

func lineHash(path, line string) string {
	sum := sha256.Sum256([]byte(path + "\x00" + line))
	return hex.EncodeToString(sum[:])
}

func parseAllow(list string) map[string]bool {
	allowed := map[string]bool{}
	for _, l := range strings.Split(list, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			allowed[strings.ToLower(l)] = true
		}
	}
	return allowed
}

func isWord(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// parseTerms returns the lowercase terms of a newline-separated list.
func parseTerms(list string) []string {
	var terms []string
	for _, t := range strings.Split(list, "\n") {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			terms = append(terms, t)
		}
	}
	return terms
}

// find returns the terms that occur in line as whole words, ignoring case. A
// boundary is needed only where the term itself starts or ends with a word
// character.
func find(line string, terms []string) []string {
	low := strings.ToLower(line)
	var out []string
	for _, t := range terms {
		for from := 0; ; {
			i := strings.Index(low[from:], t)
			if i < 0 {
				break
			}
			start, end := from+i, from+i+len(t)
			from = start + 1
			if isWord(t[0]) && start > 0 && isWord(low[start-1]) {
				continue
			}
			if isWord(t[len(t)-1]) && end < len(low) && isWord(low[end]) {
				continue
			}
			out = append(out, t)
			break
		}
	}
	return out
}

func scan(where string, text []byte, terms []string, allowed map[string]bool) []hit {
	var hits []hit
	for i, line := range strings.Split(string(text), "\n") {
		var hash string
		if allowed != nil {
			hash = lineHash(where, line)
			if allowed[hash] {
				continue
			}
		}
		for _, t := range find(line, terms) {
			hits = append(hits, hit{where, i + 1, t, hash})
		}
	}
	return hits
}

func git(args ...string) ([]byte, error) {
	return exec.Command("git", args...).Output()
}

func run(list string, ci bool) ([]hit, error) {
	terms := parseTerms(list)
	if len(terms) == 0 {
		if ci {
			return nil, fmt.Errorf("LEAK_DENYLIST is empty")
		}
		fmt.Fprintln(os.Stderr, "leaklint: LEAK_DENYLIST is empty; skipped")
		return nil, nil
	}
	names, err := git("ls-files", "-z")
	if err != nil {
		return nil, err
	}
	var allowed map[string]bool
	if data, err := os.ReadFile(allowFile); err == nil {
		allowed = parseAllow(string(data))
	}
	if allowed == nil {
		allowed = map[string]bool{}
	}
	var hits []hit
	for i, name := range bytes.Split(bytes.TrimSuffix(names, []byte{0}), []byte{0}) {
		if string(name) == allowFile {
			continue
		}
		hits = append(hits, scan(fmt.Sprintf("tracked path %d of git ls-files", i+1), name, terms, nil)...)
		data, err := os.ReadFile(string(name))
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		hits = append(hits, scan(string(name), data, terms, allowed)...)
	}
	log, err := git("log", "--no-merges", "--format=%H%n%an%n%ae%n%cn%n%ce%n%B%x01")
	if err != nil {
		return nil, err
	}
	for _, c := range bytes.Split(log, []byte{1}) {
		c = bytes.TrimLeft(c, "\n")
		if len(c) < 40 {
			continue
		}
		hits = append(hits, scan("commit "+string(c[:12]), c, terms, allowed)...)
	}
	return hits, nil
}

func hashNote(hash string) string {
	if hash == "" {
		return ""
	}
	return " (" + allowFile + " " + hash + ")"
}

func main() {
	hits, err := run(os.Getenv("LEAK_DENYLIST"), os.Getenv("CI") != "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "leaklint:", err)
		os.Exit(1)
	}
	terms := parseTerms(os.Getenv("LEAK_DENYLIST"))
	for _, h := range hits {
		fmt.Printf("%s:%d: denied term #%d%s\n", h.where, h.line, slices.Index(terms, h.term)+1, hashNote(h.hash))
	}
	if len(hits) > 0 {
		os.Exit(1)
	}
}
