package prompt

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A document that does not fit is split into passages, and the ones closest to the question are sent.
// Ranking is by words (BM25), not embeddings: a second model would evict the chat model from memory.

const (
	passageBytes     = 900 // about a third of a page: small enough to send several, large enough to make sense
	passageOverhead  = 40  // page mark and gap mark around a passage
	maxHeadingBytes  = 120
	stemRunes        = 6
	stemWeight       = 0.5  // a match on the word stem, next to 1 for the exact word
	previousWeight   = 0.35 // words of the question before, so that "and what about X?" still works
	neighbourWeight  = 0.25 // an answer often continues in the next passage
	namedFileBoost   = 1.5
	requested        = 1e6 // ranks a page or section the user asked for above every word match
	bm25K1, bm25B    = 1.2, 0.75
	maxPagesPerRange = 50
	maxQueryKeys     = 256 // bounds the work for a very long question
)

var (
	pageMarkRe = regexp.MustCompile(`^\[Page (\d{1,6})\]$`)
	// Many files have headings without heading styles, so "Chapter 7" and "4.2 Deposits" count too.
	headingRe = regexp.MustCompile(`^(?:#{1,6} \S.*|(?i:chapter|section|article|part|appendix|annex|clause|schedule) (?:\d|[IVXLC]+\b|[A-Z]\b)[^.;]{0,50}|\d{1,2}(?:\.\d{1,2}){1,3}\.? \p{Lu}[^.;]{1,60})$`)
	pageRefRe = regexp.MustCompile(`(?i)\b(?:pages?|pp?\.|pg\.?)\s*(\d{1,5})(?:\s*(-|–|to|through|and|&|,)\s*(\d{1,5})\b)?`)
	// sectionRefRe finds "section 4.2" in a question; sectionRe finds "Section 4.2 Fees" or "4.2 Fees" in a heading.
	sectionRefRe = regexp.MustCompile(`(?i)\b(chapter|section|article|part|appendix|annex|clause|schedule)\s+(\d[\d.]*|[ivxlc]+\b|[a-z]\b)`)
	sectionRe    = regexp.MustCompile(`(?i)^(?:#+ )?(?:(chapter|section|article|part|appendix|annex|clause|schedule) )?(\d[\d.]*|[ivxlc]+\b|[a-z]\b)`)
	summaryRe    = regexp.MustCompile(`(?i)\b(?:summar\w*|overview|tl;?dr|gist|key (?:points|takeaways)|main (?:points|ideas?))`)
)

// stopWords carry no information about where an answer is. Other languages rely on the ranking alone,
// which already discounts words that are everywhere.
var stopWords = func() map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(`a about chapter chapters section sections all also an and any are as at attached attachment be been but by
		can could describe did do document does doc docx explain file for from give had has have he her his how i
		if in into is it its key list main me more my of on or our overview page pages pdf please point points
		said say says she should show so some summarise summarize summary takeaways tell text than that the their
		them then there these they this those to us was we were what when where which who whom why will with
		would you your`) {
		set[w] = true
	}
	return set
}()

// passage is a stretch of one document.
type passage struct {
	doc     int
	text    string
	page    int    // 0 when the document has no page marks
	section string // the heading it belongs to
	heading string // the same, unless the text already begins with it
	score   float64
	picked  bool
}

func (p *passage) cost() int { return len(p.text) + len(p.heading) + passageOverhead }

// splitPassages cuts a document at page breaks, then headings and blank lines, then lines and sentences.
func splitPassages(doc int, text string) []passage {
	var out []passage
	var page int
	var heading, startSection, startHeading string
	joinable := false   // the passage before is on the same page and in the same section
	start, end := -1, 0 // the passage being collected is text[start:end]
	flush := func() {
		if start >= 0 {
			if body := strings.TrimSpace(text[start:end]); body != "" {
				if last := len(out) - 1; joinable && len(body) < passageBytes/3 && out[last].section == startSection {
					out[last].text += "\n" + body // the end of a page is too short to stand alone
				} else {
					out = append(out, passage{doc: doc, text: body, page: page, section: startSection, heading: startHeading})
				}
				joinable = true
			}
		}
		start = -1
	}
	add := func(from, to int) {
		if start >= 0 && to-start > passageBytes {
			flush()
		}
		if start < 0 {
			start, startSection, startHeading = from, heading, heading
		}
		end = to
	}
	pos := 0
	for line := range strings.Lines(text) {
		from := pos
		pos += len(line)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if start >= 0 && end-start >= passageBytes*2/3 {
				flush()
			}
			continue
		}
		if m := pageMarkRe.FindStringSubmatch(trimmed); m != nil {
			flush()
			joinable = false
			page, _ = strconv.Atoi(m[1])
			continue
		}
		if headingRe.MatchString(trimmed) {
			if start >= 0 && end-start >= passageBytes/3 {
				flush()
			}
			add(from, pos)
			heading = trimmed[:runeCut(trimmed, maxHeadingBytes)]
			if start == from {
				startSection, startHeading = heading, ""
			}
			continue
		}
		for pos-from > passageBytes { // a Word paragraph is one line, whatever its length
			cut := from + sentenceCut(text[from:pos])
			add(from, cut)
			from = cut
		}
		add(from, pos)
	}
	flush()
	return out
}

// sentenceCut returns where to split a line that is longer than a passage.
func sentenceCut(line string) int {
	limit := runeCut(line, passageBytes)
	head := line[:limit]
	for _, sep := range []string{". ", "。", "; ", " "} {
		if i := strings.LastIndex(head, sep); i >= passageBytes/2 {
			return i + len(sep)
		}
	}
	return limit
}

// runeCut returns the largest cut of at most limit bytes that does not split a character.
func runeCut(s string, limit int) int {
	if len(s) <= limit {
		return len(s)
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return limit
}

// eachWord calls fn with every lower-case word. Scripts without spaces give pairs of characters.
// The slice is only valid during the call.
func eachWord(text string, fn func(word []rune)) {
	word := make([]rune, 0, 32)
	var pair [2]rune
	flush := func() {
		if len(word) > 0 {
			fn(word)
			word = word[:0]
		}
	}
	prev := rune(0)
	for i, r := range text {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai):
			flush()
			if prev != 0 {
				pair = [2]rune{prev, r}
				fn(pair[:])
			}
			prev = r
			continue
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			if len(word) < 64 {
				word = append(word, unicode.ToLower(r))
			}
		case (r == '.' || r == ',') && len(word) > 0 && unicode.IsDigit(word[len(word)-1]) && i+1 < len(text) && text[i+1] >= '0' && text[i+1] <= '9':
			word = append(word, r) // 4.2 and 1,500 are one word
		default:
			flush()
		}
		prev = 0
	}
	flush()
}

// stem shortens a word so that its common forms meet: "terminated" and "termination", "fees" and "fee".
func stem(w []rune) []rune {
	if len(w) <= 3 || unicode.IsDigit(w[0]) {
		return w
	}
	ends := func(s string) bool { return len(w) > len(s) && string(w[len(w)-len(s):]) == s }
	switch {
	case ends("ies"):
		w = append(slices.Clone(w[:len(w)-3]), 'y')
	case ends("xes"), ends("ches"), ends("shes"), ends("sses"):
		w = w[:len(w)-2]
	case ends("s") && !ends("ss") && !ends("us") && !ends("is"):
		w = w[:len(w)-1]
	case ends("ing") && len(w) >= 7:
		w = w[:len(w)-3]
	case ends("ed") && len(w) >= 6:
		w = w[:len(w)-2]
	}
	return w[:min(len(w), stemRunes)]
}

// query is what to look for. Stems are kept apart from exact words by a leading "~".
type query struct {
	index    map[string]int
	weights  []float64
	pages    map[int]bool
	sections [][2]string     // label and number, as in "section" "4.2"
	files    map[string]bool // words that name an attached file
	summary  bool
}

func (q *query) add(word []rune, weight float64) {
	for _, t := range [2]struct {
		key    string
		weight float64
	}{{string(word), weight}, {"~" + string(stem(word)), weight * stemWeight}} {
		if _, ok := q.index[t.key]; !ok && len(q.weights) < maxQueryKeys {
			q.index[t.key] = len(q.weights)
			q.weights = append(q.weights, t.weight)
		}
	}
}

// parseQuery reads the question and, with less weight, the one before it.
func parseQuery(question, previous string, docs []Document) query {
	q := query{index: map[string]int{}, pages: map[int]bool{}, files: map[string]bool{}, summary: summaryRe.MatchString(question)}
	for _, m := range pageRefRe.FindAllStringSubmatch(question, -1) {
		first, _ := strconv.Atoi(m[1])
		last := first
		if m[3] != "" {
			last, _ = strconv.Atoi(m[3])
		}
		q.pages[first], q.pages[last] = true, true
		if m[2] != "and" && m[2] != "&" && m[2] != "," {
			for p := first; p < last && p < first+maxPagesPerRange; p++ {
				q.pages[p] = true
			}
		}
	}
	for _, m := range sectionRefRe.FindAllStringSubmatch(question, -1) {
		q.sections = append(q.sections, [2]string{strings.ToLower(m[1]), strings.ToLower(strings.TrimRight(m[2], "."))})
	}
	names := map[string]bool{}
	for _, d := range docs {
		eachWord(d.Name, func(w []rune) { names[string(w)] = true })
	}
	var named [][]rune
	eachWord(pageRefRe.ReplaceAllString(question, " "), func(w []rune) {
		switch s := string(w); {
		case stopWords[s] || len(w) == 1 && w[0] < 0x80 && !unicode.IsDigit(w[0]):
		case names[s]: // "summarize lease.pdf" asks for that file, not for the word "lease"
			q.files[s] = true
			named = append(named, slices.Clone(w))
		default:
			q.add(w, 1)
		}
	})
	if q.summary && len(q.weights) == 0 {
		return q
	}
	if len(q.weights) == 0 {
		for _, w := range named {
			q.add(w, 1)
		}
	}
	eachWord(pageRefRe.ReplaceAllString(previous, " "), func(w []rune) {
		if s := string(w); !stopWords[s] && !names[s] && (len(w) > 1 || unicode.IsDigit(w[0])) {
			q.add(w, previousWeight)
		}
	})
	return q
}

// wantsSection reports whether the question names the section with this heading. "Section 4" includes 4.2.
func (q *query) wantsSection(heading string) bool {
	if len(q.sections) == 0 || heading == "" {
		return false
	}
	m := sectionRe.FindStringSubmatch(heading)
	if m == nil {
		return false
	}
	label, number := strings.ToLower(m[1]), strings.ToLower(strings.TrimRight(m[2], "."))
	for _, s := range q.sections {
		if (label == "" && number[0] <= '9' || label == s[0]) && (number == s[1] || strings.HasPrefix(number, s[1]+".")) {
			return true
		}
	}
	return false
}

// rank scores the passages and reports whether any of them matches.
func (q *query) rank(ps []passage, docs []Document) bool {
	if len(ps) == 0 || len(q.weights) == 0 && len(q.pages) == 0 && len(q.sections) == 0 {
		return false
	}
	terms := len(q.weights)
	counts := make([]uint16, len(ps)*terms)
	lengths := make([]int, len(ps))
	found := make([]int, terms) // passages that contain a term
	total := 0
	key := make([]byte, 0, 128)
	for i := range ps {
		row := counts[i*terms : (i+1)*terms]
		count := func(w []rune) {
			lengths[i]++
			key = key[:0]
			for _, r := range w {
				key = utf8.AppendRune(key, r)
			}
			if t, ok := q.index[string(key)]; ok {
				row[t]++
			}
			key = append(key[:0], '~')
			for _, r := range stem(w) {
				key = utf8.AppendRune(key, r)
			}
			if t, ok := q.index[string(key)]; ok {
				row[t]++
			}
		}
		eachWord(ps[i].text, count)
		eachWord(ps[i].heading, count)
		for t, n := range row {
			if n > 0 {
				found[t]++
			}
		}
		total += lengths[i]
	}
	average := max(float64(total)/float64(len(ps)), 1)
	raw := make([]float64, len(ps))
	for i := range ps {
		norm := bm25K1 * (1 - bm25B + bm25B*float64(lengths[i])/average)
		for t, n := range counts[i*terms : (i+1)*terms] {
			if n > 0 {
				idf := math.Log(1 + (float64(len(ps)-found[t])+0.5)/(float64(found[t])+0.5))
				raw[i] += q.weights[t] * idf * float64(n) * (bm25K1 + 1) / (float64(n) + norm)
			}
		}
	}
	boost := make([]float64, len(docs))
	for d := range docs {
		boost[d] = 1
		eachWord(docs[d].Name, func(w []rune) {
			if q.files[string(w)] {
				boost[d] = namedFileBoost
			}
		})
	}
	matched := false
	for i := range ps {
		s := raw[i]
		if i > 0 && ps[i-1].doc == ps[i].doc {
			s += neighbourWeight * raw[i-1]
		}
		if i+1 < len(ps) && ps[i+1].doc == ps[i].doc {
			s += neighbourWeight * raw[i+1]
		}
		s *= boost[ps[i].doc]
		if q.pages[ps[i].page] && ps[i].page > 0 || q.wantsSection(ps[i].section) {
			s += requested
		}
		ps[i].score = s
		matched = matched || s > 0
	}
	return matched
}

// pick marks the passages to send within room bytes. Without any match it samples the documents evenly,
// which also is the right answer to "summarize this".
func pick(ps []passage, docCount, room int, matched bool) {
	take := func(i int) {
		if c := ps[i].cost(); !ps[i].picked && c <= room {
			ps[i].picked = true
			room -= c
		}
	}
	first := make([]int, docCount+1) // passages of document d are ps[first[d]:first[d+1]]
	for d, i := 0, 0; d < docCount; d++ {
		first[d] = i
		for i < len(ps) && ps[i].doc == d {
			i++
		}
		first[d+1] = i
	}
	if !matched {
		for d := range docCount {
			n := first[d+1] - first[d]
			share := room / (docCount - d)
			spare := room - share
			room = share
			k := min(n, max(share/(passageBytes+passageOverhead), 1))
			if n > 0 { // the ends first: they hold the title and the conclusion
				take(first[d])
				take(first[d+1] - 1)
			}
			for j := range k {
				take(first[d] + j*(n-1)/max(k-1, 1))
			}
			room += spare
		}
		return
	}
	order := make([]int, len(ps))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(ps[b].score, ps[a].score) })
	// The best passage of every document first, so that two files can be compared.
	seen := make([]bool, docCount)
	for _, i := range order {
		if d := ps[i].doc; !seen[d] && ps[i].score > 0 {
			seen[d] = true
			take(i)
		}
	}
	// The opening says what a document is: title, author, date.
	if room >= 3*passageBytes {
		for d := range docCount {
			if seen[d] && first[d] < first[d+1] {
				take(first[d])
			}
		}
	}
	for _, i := range order {
		if ps[i].score > 0 {
			take(i)
		}
	}
}
