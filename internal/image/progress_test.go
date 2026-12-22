package image

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
)

// The engine reports each stage and picture from zero, but the bar has to cover the whole job.
func TestProgress_CoversTheSetAndNeverGoesBack(t *testing.T) {
	stages := []string{
		`{"stage":"queued","completed":null,"total":null}`,
		`{"stage":"loading","pass":0,"completed":149,"total":298}`,
		`{"stage":"preparing","pass":1,"completed":null,"total":null}`,
		`{"stage":"loading","pass":1,"completed":0,"total":41}`,
		`{"stage":"loading","pass":1,"completed":41,"total":41}`,
		`{"stage":"sampling","completed":0,"total":4}`,
		`{"stage":"sampling","completed":2,"total":4}`,
		`{"stage":"something new","completed":1,"total":2}`,
		`{"stage":"sampling","completed":4,"total":4}`,
		`{"stage":"loading","pass":1,"completed":1,"total":2}`,
		`{"stage":"vae_decode","completed":null,"total":null}`,
	}
	var poll atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sdcpp/v1/img_gen", func(w http.ResponseWriter, _ *http.Request) {
		poll.Store(0)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"j","status":"queued","progress":` + stages[0] + `}`))
	})
	mux.HandleFunc("GET /sdcpp/v1/jobs/j", func(w http.ResponseWriter, _ *http.Request) {
		if n := int(poll.Add(1)); n < len(stages) {
			_, _ = w.Write([]byte(`{"id":"j","status":"generating","progress":` + stages[n] + `}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"j","status":"completed","result":{"images":[{"b64_json":"aW1hZ2U="}]},"progress":{"stage":"encoding","completed":1,"total":1}}`))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	a := NewSDServerAdapter(ts.URL, admission.NewController(2))
	a.pollInterval = time.Millisecond

	var seen []Progress
	err := a.Generate(t.Context(), []Request{{Prompt: "a"}, {Prompt: "b"}}, func(p Progress) { seen = append(seen, p) }, func(int, []byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSortedFunc(seen, func(a, b Progress) int { return a.Percent - b.Percent }) {
		t.Errorf("the bar went back: %+v", seen)
	}
	half := Progress{Stage: StageDrawing, Step: 2, Steps: 4, Picture: 2, Pictures: 2, Percent: (100 + (imageSpans["sampling"].from+imageSpans["sampling"].to)/2) / 2}
	loaded := Progress{Stage: StageDrawing, Picture: 1, Pictures: 2, Percent: imageSpans["sampling"].from / 2}
	if !slices.Contains(seen, loaded) {
		t.Errorf("want %+v among %+v", loaded, seen)
	}
	afterDrawing := false
	for _, p := range seen {
		if p.Picture == 1 {
			afterDrawing = afterDrawing || p.Stage == StageDrawing
			if afterDrawing && p.Stage == StageLoading {
				t.Errorf("went back to loading: %+v", seen)
			}
		}
	}
	if seen[0].Stage != StageWaiting || seen[1].Stage != StageLoading || !slices.Contains(seen, half) || seen[len(seen)-1].Percent != 100 {
		t.Errorf("want %+v among %+v", half, seen)
	}
}
