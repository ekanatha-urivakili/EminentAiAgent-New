package httpapi

import (
	"regexp"
	"strconv"
	"strings"
)

const maxGeneratedPictures = 6

var (
	imageCountPattern = regexp.MustCompile(`(?i)\b(\d+|one|two|three|four|five|six|seven|eight|nine|ten)\s*(?:(?:separate|different|individual|new)\s+)?(?:images?|pictures?|photos?|pages?|slides?|variations?)\b`)
	imageTextPattern  = regexp.MustCompile(`(?i)\b(?:infographics?|checklists?|cheat sheets?|top\s+\d+|(?:issues|risks|steps|tips)\s+list|list\s+of|how to resolve|handwritten (?:notes|text|list)|with (?:human writing|handwriting|the words|the text)|(?:says|reading)\s+["“])`)
	notebookPattern   = regexp.MustCompile(`(?i)\b(?:notebook|ruled paper|lined paper|handwrit(?:ing|ten)|human writing)\b`)
)

func generatedPictureCount(prompt string) (int, string) {
	match := imageCountPattern.FindStringSubmatchIndex(prompt)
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
	return count, prompt[:match[0]] + "a single image" + prompt[match[1]:]
}
