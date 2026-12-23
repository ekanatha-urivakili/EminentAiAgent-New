package routing

import (
	"regexp"
	"strings"
	"testing"
)

func TestPhotoEdit_TellsEditsFromQuestions(t *testing.T) {
	match, except := regexp.MustCompile("(?i)"+PhotoEdit.Match), regexp.MustCompile("(?i)"+PhotoEdit.Except)
	for text, want := range map[string]bool{
		"add a nose ring":    true,
		"Adding a nose ring": true,
		"Can you please add a nose ring to this woman?":  true,
		"i want you to add a nose ring":                  true,
		"I’d like you to put sunglasses on him":          true,
		"now make it gold":                               true,
		"give her a nose ring":                           true,
		"make the background a beach":                    true,
		"Remove the person on the left":                  true,
		"turn this into a watercolor painting":           true,
		"what is this?":                                  false,
		"Is she wearing a nose ring?":                    false,
		"how do I add a nose ring in Photoshop?":         false,
		"add up the numbers in this receipt":             false,
		"add a caption for this photo":                   false,
		"make a list of everything here":                 false,
		"turn this into a table":                         false,
		"convert this to JSON":                           false,
		"change this function to return an error":        false,
		"make it shorter":                                false,
		"give me a summary":                              false,
		"/translate add a nose ring":                     false,
		"The report says to remove the old photo. True?": false,
	} {
		if got := match.MatchString(text) && !except.MatchString(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}

// The chat model once refused an edit by citing its own rules, and never named the command that does it.
func TestRoute_PhotoTurnsNameTheEditCommand(t *testing.T) {
	if d := Route("she should have a nose ring", "", true); !strings.Contains(d.StyleHint, "/generate-image") {
		t.Errorf("no guidance for a photo: %+v", d)
	}
	if d := Route("/translate", "", true); strings.Contains(d.StyleHint, "/generate-image") {
		t.Errorf("the skill lost its own guidance: %+v", d)
	}
}

func TestStyleReference_TellsExamplesFromEdits(t *testing.T) {
	style, edit := regexp.MustCompile("(?i)"+StyleReference), regexp.MustCompile("(?i)"+PhotoEdit.Match)
	for text, want := range map[string]bool{
		"a red bicycle in this style":                             true,
		"4 images of city landmarks in the same style":            true,
		"a fox, use the style of the attached picture":            true,
		"an owl with the look of these example images":            true,
		"3 posters in the same art style":                         true,
		"a lighthouse in this flat illustration style":            true,
		"make the background a beach":                             false,
		"add a hat in the same style":                             false,
		"turn this into a watercolor painting":                    false,
		"a portrait in the style of a 1920s poster":               false,
		"in the style of Art Deco":                                false,
		"change her hairstyle":                                    false,
		"a picture of a person who looks at the photo on a table": false,
	} {
		if got := style.MatchString(text) && !edit.MatchString(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}
