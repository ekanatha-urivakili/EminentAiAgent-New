package prompt

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/eminentai/eminentai-local/internal/guardrails"
)

// A chat that outgrows the context loses its oldest messages. Without them the model denies what was said,
// or invents it. So the messages that were left out are searched like a long document, and what matches the
// newest question goes along with that question.

const (
	minRecallBytes = 600      // less than this is not worth the room
	maxRecallBytes = 12 << 10 // enough for any question, also in a very large context
	recallLine     = 160      // a message in the list of what the user wrote
	recallOverhead = 24       // number, role and line break
	recallNote     = "[This chat is longer than what fits here. Below are parts of its earlier messages, numbered from the start of the chat; the messages after #%d are above, in order. \"...\" marks text that was left out. Use them for questions about what was said before. If the answer is in neither place, say that you could not find it. Do not mention these notes or tags.]\n"
)

// looksBack finds questions about the chat itself. Words such as "before" alone are too common to count.
var looksBack = regexp.MustCompile(`(?i)^\s*/recall\b|\b(?:above|earlier|previous(?:ly)?|remember|recall|remind me|so far|scroll (?:up|back)|(?:this|our|the) (?:chat|conversation)|` +
	`(?:first|second|third|last|initial|original|old|older|\d+(?:st|nd|rd|th)) (?:messages?|questions?|prompts?|things?)|my (?:messages|questions)|` +
	`(?:did|have|had) (?:i|you|we) (?:already |just |ever )?(?:say|said|ask|asked|tell|told|mention|mentioned|write|wrote|written|send|sent|discuss|discussed|talk|talked|call|called|agree|agreed|decide|decided)|` +
	`(?:i|you|we) (?:already |just )?(?:said|asked|told|mentioned|wrote|sent|discussed|talked|agreed|decided|gave|shared)|(?:at|from) the (?:start|beginning))\b`)

// refersToChat looks at the ends of the question only: a long text in between is quoted, not asked.
func refersToChat(question string) bool {
	const end = 300
	if len(question) > 2*end {
		question = question[:runeCut(question, end)] + "\n" + strings.ToValidUTF8(question[len(question)-end:], "")
	}
	return looksBack.MatchString(question)
}

// recall returns the parts of the left out turns that belong to the question, in at most room bytes, and how
// many messages they come from. A question about the chat itself also gets the list of what the user wrote.
func recall(left []ChatTurn, question, previous string, room int) (string, int) {
	about := refersToChat(question)
	if !about {
		room = room * 2 / 3 // a guess that the topic came up before must not push out recent messages
	}
	room = min(room, maxRecallBytes) - len(recallNote) - 80 // the delimiters
	if room < minRecallBytes {
		return "", 0
	}

	q := parseQuery(looksBack.ReplaceAllString(question, " "), previous, nil)
	names := make([]Document, len(left)) // to rank, every message is a document without a name
	var ps []passage
	for i, t := range left {
		ps = append(ps, splitPassages(i, t.Content)...)
	}
	q.rank(ps, names)
	order := make([]int, 0, len(ps))
	for i := range ps {
		if ps[i].score > 0 && (about || q.covers(ps[i].text)) {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(ps[b].score, ps[a].score) })

	matches := room
	if about {
		matches = room * 3 / 5 // the rest is for the list
	}
	seen := make([]bool, len(left))
	for _, i := range order {
		c := len(ps[i].text) + recallOverhead
		if c > matches || ps[i].picked {
			continue
		}
		ps[i].picked, seen[ps[i].doc] = true, true
		matches -= c
		room -= c
	}

	lines := make([]string, len(left))
	if about {
		list := func(i int) {
			if seen[i] || left[i].Role != "user" {
				return
			}
			text := strings.Join(strings.Fields(left[i].Content), " ")
			if cut := runeCut(text, recallLine); cut < len(text) {
				text = text[:cut] + " ..."
			}
			if c := len(text) + recallOverhead; text != "" && c <= room {
				lines[i], seen[i] = text, true
				room -= c
			}
		}
		for i := range min(2, len(left)) { // how the chat began is asked for most
			list(i)
		}
		for i := len(left) - 1; i >= 0; i-- {
			list(i)
		}
	}
	for i := range ps {
		p := &ps[i]
		if !p.picked {
			continue
		}
		whole := len(strings.TrimSpace(left[p.doc].Content)) == len(p.text)
		if lines[p.doc] == "" && !whole && (i == 0 || ps[i-1].doc != p.doc || !ps[i-1].picked) {
			lines[p.doc] = "..."
		}
		lines[p.doc] = strings.TrimPrefix(lines[p.doc]+" "+p.text, " ")
		if !whole && (i+1 == len(ps) || ps[i+1].doc != p.doc || !ps[i+1].picked) {
			lines[p.doc] += " ..."
		}
	}
	var b strings.Builder
	n := 0
	for i, line := range lines {
		if line == "" {
			continue
		}
		n++
		b.WriteString("#" + strconv.Itoa(i+1) + " " + left[i].Role + ": " + line + "\n")
	}
	if n == 0 {
		return "", 0
	}
	// The messages can quote files and pages, so they are data here, too.
	return fmt.Sprintf(recallNote, len(left)) + guardrails.WrapUntrustedDocument("earlier messages of this chat", strings.TrimSuffix(b.String(), "\n")) + "\n\n", n
}

// covers reports whether a text has at least half of the words of the question, and two when there are several.
// One shared word says little within a single chat.
func (q *query) covers(text string) bool {
	total := 0
	for _, w := range q.weights {
		if w == stemWeight { // the stems of the question itself, not of the one before
			total++
		}
	}
	hits := map[int]bool{}
	eachWord(text, func(w []rune) {
		if t, ok := q.index["~"+string(stem(w))]; ok && q.weights[t] == stemWeight {
			hits[t] = true
		}
	})
	return total > 0 && 2*len(hits) >= total && len(hits) >= min(total, 2)
}
