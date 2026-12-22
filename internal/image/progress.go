package image

// Stages of a job, as the page shows them.
const (
	StageWaiting   = "waiting"   // for the GPU, which something else is using
	StageLoading   = "loading"   // the engine starts and reads the model
	StageReading   = "reading"   // the prompt is encoded
	StageDrawing   = "drawing"   // counted in steps
	StageFinishing = "finishing" // the result is decoded and written
)

// Progress says how far a job is. Percent covers the whole job, including every picture of a set, and
// never goes back.
type Progress struct {
	Stage    string `json:"stage"`
	Step     int    `json:"step,omitempty"`
	Steps    int    `json:"steps,omitempty"`
	Picture  int    `json:"picture,omitempty"` // counted from 1, only for a set
	Pictures int    `json:"pictures,omitempty"`
	Percent  int    `json:"percent"`
}

// engineProgress is what sd-server reports. Completed and Total are null in stages it cannot count.
type engineProgress struct {
	Stage     string `json:"stage"`
	Pass      int    `json:"pass"` // zero until the picture itself is worked on
	Completed *int64 `json:"completed"`
	Total     *int64 `json:"total"`
}

// span is the part of the bar, in percent, that one stage fills.
type span struct {
	name     string
	from, to int
}

// The spans follow the measured share of each stage. A stage that the engine cannot count stays at its
// start, because a bar that moves by itself would say nothing about the job. "loading" comes twice: the
// text encoder in pass 0, and then the model that draws.
var (
	imageSpans = map[string]span{
		"loading": {StageLoading, 1, 12}, "preparing": {StageReading, 12, 20}, "conditioning": {StageReading, 12, 20},
		"loading model": {StageLoading, 20, 32}, "vae_encode": {StageReading, 20, 20},
		"sampling": {StageDrawing, 32, 90}, "vae_decode": {StageFinishing, 90, 99}, "encoding": {StageFinishing, 99, 100},
	}
	videoSpans = map[string]span{
		"loading": {StageLoading, 0, 2}, "preparing": {StageReading, 2, 4}, "conditioning": {StageReading, 2, 4},
		"loading model": {StageLoading, 4, 6},
		"sampling":      {StageDrawing, 6, 94}, "vae_decode": {StageFinishing, 94, 99}, "encoding": {StageFinishing, 99, 100},
	}
)

// tracker turns the stages of one or more jobs into a single bar.
type tracker struct {
	spans    map[string]span
	pictures int
	picture  int  // index of the current one
	drawn    bool // drawing of the current one has begun
	last     Progress
	report   func(Progress)
}

func newTracker(spans map[string]span, pictures int, report func(Progress)) *tracker {
	return &tracker{spans: spans, pictures: pictures, report: report}
}

// next starts the picture with this index.
func (t *tracker) next(index int) { t.picture, t.drawn = index, false }

func (t *tracker) stage(name string) { t.emit(Progress{Stage: name}, 0) }

func (t *tracker) update(p engineProgress) {
	name := p.Stage
	switch {
	case name == "sampling":
		t.drawn = true
	case name == "loading" && t.drawn: // the decoder, which some models load last
		name = "vae_decode"
		p.Completed = nil
	case name == "loading" && p.Pass > 0:
		name = "loading model"
	}
	s, ok := t.spans[name]
	if !ok {
		return // the engine may add stages; the bar stays where it is
	}
	out, percent := Progress{Stage: s.name}, s.from
	if p.Completed != nil && p.Total != nil && *p.Total > 0 {
		done := min(max(*p.Completed, 0), *p.Total)
		percent += int(int64(s.to-s.from) * done / *p.Total)
		if s.name == StageDrawing {
			out.Step, out.Steps = int(done), int(*p.Total)
		}
		if name == "loading model" && done == *p.Total {
			out.Stage = StageDrawing // the engine is silent until the first step is done, minutes for a video
		}
	}
	t.emit(out, percent)
}

// emit reports p when it differs from the last report. percent is that of the current picture.
func (t *tracker) emit(p Progress, percent int) {
	if t.report == nil {
		return
	}
	p.Percent = max((t.picture*100+percent)/t.pictures, t.last.Percent)
	if t.pictures > 1 {
		p.Picture, p.Pictures = t.picture+1, t.pictures
	}
	if p != t.last {
		t.last = p
		t.report(p)
	}
}
