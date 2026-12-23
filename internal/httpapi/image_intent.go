package httpapi

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	maxGeneratedPictures = 6
	maxGeneratedGIFs     = 3 // each takes about a minute or more of the GPU
)

const countWords = `\d+|one|two|three|four|five|six|seven|eight|nine|ten`

var (
	gifCountPattern   = regexp.MustCompile(`(?i)\b(` + countWords + `)\s*(?:(?:separate|different|individual|new|looping|animated|short)\s+){0,2}(?:gifs?|animations?|clips?|loops?|variations?|versions?)\b`)
	imageCountPattern = regexp.MustCompile(`(?i)\b(` + countWords + `)\s*(?:(?:separate|different|individual|new)\s+)?(?:images?|pictures?|photos?|pages?|slides?|variations?)\b`)
	imageTextPattern  = regexp.MustCompile(`(?i)\b(?:infographics?|checklists?|cheat sheets?|top\s+\d+|(?:issues|risks|steps|tips)\s+list|list\s+of|how to resolve|handwritten (?:notes|text|list)|with (?:human writing|handwriting|the words|the text)|(?:says|reading)\s+["“])`)
	notebookPattern   = regexp.MustCompile(`(?i)\b(?:notebook|ruled paper|lined paper|handwrit(?:ing|ten)|human writing)\b`)
)

func generatedPictureCount(prompt string) (int, string) {
	return requestedCount(prompt, imageCountPattern, "a single image")
}

func generatedGIFCount(prompt string) (int, string) {
	return requestedCount(prompt, gifCountPattern, "a scene")
}

// requestedCount finds how many results the prompt asks for, 1 when it does not say. For more than one it
// puts single in place of the count, because each result is made from the prompt on its own.
func requestedCount(prompt string, pattern *regexp.Regexp, single string) (int, string) {
	match := pattern.FindStringSubmatchIndex(prompt)
	if match == nil {
		return 1, prompt
	}
	value := strings.ToLower(prompt[match[2]:match[3]])
	count, err := strconv.Atoi(value)
	if err != nil {
		count = 0
		for i, word := range strings.Fields("one two three four five six seven eight nine ten") {
			if value == word {
				count = i + 1
				break
			}
		}
	}
	if count <= 1 {
		return count, prompt
	}
	return count, prompt[:match[0]] + single + prompt[match[1]:]
}
