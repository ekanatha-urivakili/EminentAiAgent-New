package prompt

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

const (
	// DefaultContextTokens is assumed while a model is not loaded and cannot report its context.
	DefaultContextTokens = 4096

	bytesPerToken      = 3    // low on purpose, so code and non-Latin text also fit
	imageTokens        = 1000 // room kept for one attached image
	minShortened       = 900  // bytes; a shorter rest of a message says too little
	gapMark            = "[... text left out ...]\n"
	docOverheadBytes   = 128 // delimiters around a document
	instructionsHeader = "\n\nThe user set these preferences for tone and content. Follow them unless they conflict with the rules above:\n"
)

// Document is the text of an attached file.
type Document struct {
	Name string
	Text string
}

// ChatTurn is one saved message together with what was attached to it.
type ChatTurn struct {
	Role         string
	Content      string
	PromptSuffix string
	Documents    []Document
	Images       []string // base64

	recalled string // parts of earlier messages, in front of the newest question
}

// Excerpt tells which part of a long document was sent.
type Excerpt struct {
	Name    string `json:"name"`
	Parts   int    `json:"parts"`
	Pages   []int  `json:"pages,omitempty"`
	Sampled bool   `json:"sampled,omitempty"` // nothing matched the question, so the parts are spread evenly
}

// Fit reports what did not fit in the model's context, so the UI can say so instead of hiding it.
type Fit struct {
	DroppedMessages   int `json:"dropped_messages,omitempty"`
	RecalledMessages  int `json:"recalled_messages,omitempty"`  // of the dropped and shortened ones, those looked up for the question
	ShortenedMessages int `json:"shortened_messages,omitempty"` // sent with their middle left out

	Excerpts    []Excerpt `json:"excerpts,omitempty"`
	UnreadFiles []string  `json:"unread_files,omitempty"`
}

// Complete reports whether the whole conversation was sent.
func (f Fit) Complete() bool {
	return f.DroppedMessages == 0 && f.ShortenedMessages == 0 && len(f.Excerpts) == 0 && len(f.UnreadFiles) == 0
}

// BuildChat turns a saved branch into model messages that fit in contextTokens. The newest turn always
// goes along; older turns are added from newest to oldest while there is room. Documents stay whole in
// their own message when all of them fit. Otherwise the parts that match the newest question go with
// that question, which leaves the earlier messages unchanged and so keeps them in the prefix cache. The
// same goes for what recall finds in the turns that were left out.
func BuildChat(instructions string, turns []ChatTurn, contextTokens int) ([]ollama.Message, string, Fit) {
	if contextTokens <= 0 {
		contextTokens = DefaultContextTokens
	}
	system := StaticSystemPreamble
	if instructions = strings.TrimSpace(instructions); instructions != "" {
		system += instructionsHeader + instructions
	}
	// A quarter of the window is kept for the reply.
	budget := contextTokens*3/4*bytesPerToken - len(system)

	msgs, fit := assemble(turns, budget)
	if fit.DroppedMessages+fit.ShortenedMessages > 0 {
		room := budget / 3
		left, last := fit.DroppedMessages, len(turns)-1
		freed := 0
		if fit.ShortenedMessages > 0 { // it frees only what was sent of it, and is searched for the rest
			freed = len(msgs[len(msgs)-1].Content)
			left++
		}
		for ; left < last && freed < room; left++ { // these make room for what is recalled
			freed += len(turns[left].Content)
		}
		previous := ""
		for _, t := range turns[:last] {
			if t.Role == "user" {
				previous = t.Content
			}
		}
		if text, n := recall(turns[:left], turns[last].Content, previous, room); n > 0 {
			turns = slices.Clone(turns)
			turns[last].recalled = text
			msgs, fit = assemble(turns, budget)
			fit.RecalledMessages = n
		}
	}
	msgs = append(msgs, ollama.Message{Role: "system", Content: system})
	slices.Reverse(msgs)
	return msgs, version(system), fit
}

// assemble returns the messages from newest to oldest.
func assemble(turns []ChatTurn, budget int) ([]ollama.Message, Fit) {
	msgs, fit := fill(turns, budget, wholeDocuments)
	if !documentsFit(turns, msgs, fit.DroppedMessages, budget) {
		return fillWithExcerpts(turns, budget)
	}
	return msgs, fit
}

// fill renders turns from newest to oldest until the budget is used up, and returns them in that order. The
// first turn that is too long is shortened when enough room is left, so that one long reply does not hide
// everything before the question. before returns the text to put in front of a turn's own text.
func fill(turns []ChatTurn, budget int, before func(ChatTurn) string) (msgs []ollama.Message, fit Fit) {
	msgs = make([]ollama.Message, 0, len(turns)+1)
	for i := len(turns) - 1; i >= 0; i-- {
		t := turns[i]
		msg := ollama.Message{Role: t.Role, Content: before(t) + t.text(), Images: t.Images}
		size := messageBytes(msg)
		if size > budget && len(msgs) > 0 {
			if budget < minShortened || len(t.Documents)+len(t.Images) > 0 {
				return msgs, Fit{DroppedMessages: i + 1}
			}
			// In steps, because a cut that moved with every new message would make Ollama read the whole prompt again.
			limit := minShortened
			for 2*limit <= budget {
				limit *= 2
			}
			return append(msgs, ollama.Message{Role: t.Role, Content: shorten(t.Content, limit)}), Fit{DroppedMessages: i, ShortenedMessages: 1}
		}
		budget -= size
		msgs = append(msgs, msg)
	}
	return msgs, Fit{}
}

// shorten keeps the beginning and the end of a text.
func shorten(text string, limit int) string {
	limit -= len(gapMark) + 2
	if len(text) <= limit {
		return text
	}
	tail := len(text) - limit/3
	for !utf8.RuneStart(text[tail]) {
		tail++
	}
	return text[:runeCut(text, limit-limit/3)] + "\n" + gapMark + text[tail:]
}

func messageBytes(m ollama.Message) int {
	return len(m.Content) + len(m.Images)*imageTokens*bytesPerToken
}

func (t ChatTurn) text() string {
	if t.PromptSuffix == "" {
		return t.recalled + t.Content
	}
	return t.recalled + t.Content + "\n\n[Guidance: " + t.PromptSuffix + "]"
}

func wholeDocuments(t ChatTurn) string {
	var b strings.Builder
	for _, doc := range t.Documents {
		b.WriteString(guardrails.WrapUntrustedDocument(doc.Name, doc.Text) + "\n\n")
	}
	return b.String()
}

// documentNames replaces documents whose text is sent with the newest question.
func documentNames(t ChatTurn) string {
	var b strings.Builder
	for _, doc := range t.Documents {
		b.WriteString("[Attached file: " + quoteName(doc.Name) + "]\n")
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	return b.String()
}

func quoteName(name string) string { return `"` + strings.ReplaceAll(name, `"`, "'") + `"` }

// documentsFit reports whether every document of the conversation was sent whole.
func documentsFit(turns []ChatTurn, newestFirst []ollama.Message, dropped, budget int) bool {
	for _, t := range turns[:dropped] {
		if len(t.Documents) > 0 {
			return false
		}
	}
	// fill sends the newest turn even when it is too large.
	return len(turns) == 0 || len(turns[len(turns)-1].Documents) == 0 || messageBytes(newestFirst[0]) <= budget
}

func fillWithExcerpts(turns []ChatTurn, budget int) ([]ollama.Message, Fit) {
	var docs []Document
	history := 0 // bytes of the older turns without their documents
	previous := ""
	newest := turns[len(turns)-1]
	for i, t := range turns {
		docs = append(docs, t.Documents...)
		if i < len(turns)-1 {
			history += len(documentNames(t)) + len(t.text()) + len(t.Images)*imageTokens*bytesPerToken
			if t.Role == "user" {
				previous = t.Content
			}
		}
	}
	room := budget - len(documentNames(newest)) - len(newest.text()) - len(newest.Images)*imageTokens*bytesPerToken
	q := parseQuery(newest.Content, previous, docs)
	// The chat so far keeps a third of the room, so that follow-up questions still make sense.
	text, fit := excerpts(docs, q, room-min(history, max(room, 0)/3))

	question := newest
	question.Documents = nil
	question.Content = documentNames(newest) + text + newest.Content
	rest := append(slices.Clone(turns[:len(turns)-1]), question)
	msgs, sent := fill(rest, budget, documentNames)
	fit.DroppedMessages, fit.ShortenedMessages = sent.DroppedMessages, sent.ShortenedMessages
	return msgs, fit
}

// excerpts renders what fits of the documents in room bytes. A document that takes no more than its even
// share is sent whole; the others compete for the rest with the passages that match the question.
func excerpts(docs []Document, q query, room int) (string, Fit) {
	const note = "[The attached files are too long to show in full. Below are %s. \"[... text left out ...]\" marks a gap, after which another part of the file begins. If the answer is not below, say that it was not in the parts you could read. Refer to files by name and do not mention these notes or tags.]\n\n"
	var fit Fit
	room -= len(note) + 64
	bySize := make([]int, len(docs))
	for i := range docs {
		bySize[i] = i
	}
	slices.SortStableFunc(bySize, func(a, b int) int { return len(docs[a].Text) - len(docs[b].Text) })
	rendered := make([]string, len(docs))
	var long []int
	for n, d := range bySize {
		size := len(docs[d].Text) + len(docs[d].Name) + docOverheadBytes
		if size <= room/(len(docs)-n) {
			rendered[d] = guardrails.WrapUntrustedDocument(docs[d].Name, docs[d].Text)
			room -= size
		} else {
			long = append(long, d)
		}
	}
	slices.Sort(long)
	var ps []passage
	names := make([]Document, len(long))
	for i, d := range long {
		names[i] = docs[d]
		ps = append(ps, splitPassages(i, docs[d].Text)...)
		room -= len(docs[d].Name) + docOverheadBytes
	}
	matched := q.rank(ps, names)
	pick(ps, len(long), room, matched)

	for i, d := range long {
		ex := Excerpt{Name: docs[d].Name, Sampled: !matched}
		var b strings.Builder
		page, gap := 0, false
		for _, p := range ps {
			if p.doc != i {
				continue
			}
			if !p.picked {
				gap = true
				continue
			}
			if gap {
				b.WriteString(gapMark)
			}
			if p.page != page {
				page = p.page
				ex.Pages = append(ex.Pages, page)
				b.WriteString("[Page " + strconv.Itoa(page) + "]\n")
			}
			if gap && p.heading != "" {
				b.WriteString(p.heading + "\n")
			}
			b.WriteString(p.text + "\n")
			ex.Parts++
			gap = false
		}
		if ex.Parts == 0 {
			fit.UnreadFiles = append(fit.UnreadFiles, docs[d].Name)
			rendered[d] = "[The attached file " + quoteName(docs[d].Name) + " did not fit and was not read.]"
			continue
		}
		if gap {
			b.WriteString(gapMark)
		}
		fit.Excerpts = append(fit.Excerpts, ex)
		rendered[d] = guardrails.WrapUntrustedDocument(docs[d].Name, strings.TrimSuffix(b.String(), "\n"))
	}
	text := strings.Join(rendered, "\n\n") + "\n\n"
	if len(fit.Excerpts) > 0 {
		kind := "samples from across them"
		if matched {
			kind = "the parts that best match the question"
		}
		text = fmt.Sprintf(note, kind) + text
	}
	return text, fit
}
