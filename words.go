package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

var (
	notText = regexp.MustCompile("`[^`]*`|https?://\\S+")
)

// vocabulary finds banned words and remembers which exceptions were needed.
type vocabulary struct {
	banned []bannedWord
	except []*exception
}

type bannedWord struct {
	word, term string
	pattern    *regexp.Regexp
}

type exception struct {
	Exception
	phrase *regexp.Regexp
	used   bool
}

// newVocabulary also reports the exceptions that cannot work.
func newVocabulary(norm Norm) (*vocabulary, []string) {
	v := &vocabulary{}
	for _, name := range sortedKeys(norm.Terms) {
		for _, word := range norm.Terms[name].Banned {
			if strings.TrimSpace(word) != "" {
				v.banned = append(v.banned, bannedWord{word, name, wordPattern(word)})
			}
		}
	}

	var problems []string
	for i, e := range norm.Except {
		problem := ""
		switch {
		case !slices.ContainsFunc(v.banned, func(b bannedWord) bool { return strings.EqualFold(b.word, e.Word) }):
			problem = fmt.Sprintf("no term bans %q", e.Word)
		case strings.TrimSpace(e.Because) == "":
			problem = "no because"
		case e.In == "" && e.Phrase == "":
			problem = "needs in or phrase"
		case e.In != "" && !doublestar.ValidatePattern(e.In):
			problem = fmt.Sprintf("bad glob %q", e.In)
		case e.Phrase != "" && len(findWord(wordPattern(e.Word), e.Phrase)) == 0:
			problem = fmt.Sprintf("phrase %q does not contain %q", e.Phrase, e.Word)
		}
		if problem != "" {
			problems = append(problems, fmt.Sprintf("except %d: %s", i+1, problem))
			continue
		}

		known := &exception{Exception: e}
		if e.Phrase != "" {
			known.phrase = wordPattern(e.Phrase)
		}
		v.except = append(v.except, known)
	}

	return v, problems
}

// check reports each banned word of a text once. file is empty for a text of the norm itself.
func (v *vocabulary) check(file, where, text string) []string {
	text = notText.ReplaceAllString(text, " ")

	var problems []string
	for _, b := range v.banned {
		found := false
		for _, at := range findWord(b.pattern, text) {
			if !v.allowed(b, file, text, at) {
				found = true
			}
		}
		if found {
			problems = append(problems, fmt.Sprintf("%s: %q is banned, use %q", where, b.word, b.term))
		}
	}

	return problems
}

// allowed marks every exception that covers the word, so the order of the exceptions does not matter.
func (v *vocabulary) allowed(b bannedWord, file, text string, at []int) bool {
	allowed := false
	for _, e := range v.except {
		if !strings.EqualFold(e.Word, b.word) {
			continue
		}
		if e.In != "" && !doublestar.MatchUnvalidated(e.In, file) {
			continue
		}
		if e.phrase != nil && !slices.ContainsFunc(findWord(e.phrase, text), func(p []int) bool {
			return p[0] <= at[0] && at[1] <= p[1]
		}) {
			continue
		}
		e.used, allowed = true, true
	}

	return allowed
}

func (v *vocabulary) unused() []string {
	var problems []string
	for _, e := range v.except {
		if !e.used {
			problems = append(problems, fmt.Sprintf("except %q (in %q, phrase %q): allows nothing, remove it", e.Word, e.In, e.Phrase))
		}
	}

	return problems
}

// wordPattern matches a word or a phrase in any case, across line breaks, with an English plural.
func wordPattern(phrase string) *regexp.Regexp {
	words := strings.Fields(phrase)
	for i, word := range words {
		words[i] = regexp.QuoteMeta(word)
	}

	return regexp.MustCompile(`(?i)` + strings.Join(words, `\s+`) + `(?:es|s)?`)
}

// findWord returns the matches that are whole words. `\b` knows only ASCII, so it cannot do this.
func findWord(pattern *regexp.Regexp, text string) [][]int {
	inWord := func(r rune) bool {
		return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r)
	}

	var whole [][]int
	for _, at := range pattern.FindAllStringIndex(text, -1) {
		before, _ := utf8.DecodeLastRuneInString(text[:at[0]])
		after, _ := utf8.DecodeRuneInString(text[at[1]:])
		if !inWord(before) && !inWord(after) {
			whole = append(whole, at)
		}
	}

	return whole
}

// splitName turns "openCaseID" into "open Case ID", so that a name is checked like a text.
func splitName(name string) string {
	var words []string
	runes := []rune(name)
	start := 0
	for i := 1; i <= len(runes); i++ {
		if i < len(runes) && !wordStarts(runes, i) {
			continue
		}
		if word := strings.TrimFunc(string(runes[start:i]), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }); word != "" {
			words = append(words, word)
		}
		start = i
	}

	return strings.Join(words, " ")
}

// wordStarts knows the borders in "caseID", "HTTPCase" and "open_case".
func wordStarts(runes []rune, i int) bool {
	prev, cur := runes[i-1], runes[i]
	if unicode.IsLetter(cur) != unicode.IsLetter(prev) {
		return true
	}
	if !unicode.IsUpper(cur) {
		return false
	}

	return !unicode.IsUpper(prev) || i+1 < len(runes) && unicode.IsLower(runes[i+1])
}
