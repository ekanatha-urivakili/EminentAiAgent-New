package image

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	stdimage "image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/hostbridge"
)

// testClip is an AVI like the one sd-server writes: a white square that moves over a blue background.
func testClip(t *testing.T, frames, side int) []byte {
	t.Helper()
	var movi bytes.Buffer
	for i := range frames {
		img := stdimage.NewRGBA(stdimage.Rect(0, 0, side, side))
		draw.Draw(img, img.Rect, stdimage.NewUniform(color.RGBA{20, 40, 200, 255}), stdimage.Point{}, draw.Src)
		draw.Draw(img, stdimage.Rect(i, 8, i+16, 24), stdimage.White, stdimage.Point{}, draw.Src)
		var raw bytes.Buffer
		if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 95}); err != nil {
			t.Fatal(err)
		}
		movi.WriteString("00dc")
		_ = binary.Write(&movi, binary.LittleEndian, uint32(raw.Len()))
		movi.Write(raw.Bytes())
		if raw.Len()%2 == 1 {
			movi.WriteByte(0)
		}
	}
	return slices.Concat([]byte("RIFF\x00\x00\x00\x00AVI LIST\x00\x00\x00\x00movi"), movi.Bytes(), []byte("idx1\x00\x00\x00\x00"))
}

func TestEncodeGIF_LoopsWithTheColorsOfTheClip(t *testing.T) {
	raw, err := encodeGIF(testClip(t, gifFrames, 64))
	if err != nil {
		t.Fatal(err)
	}
	out, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if want := gifFrames - gifFade; len(out.Image) != want || out.LoopCount != 0 || out.Delay[0] != 6 {
		t.Errorf("got %d frames, want %d, loop %d, delay %v", len(out.Image), want, out.LoopCount, out.Delay[0])
	}
	middle := out.Image[len(out.Image)/2]
	r, g, b, _ := middle.At(60, 60).RGBA()
	if near := func(v uint32, want int) bool { return max(int(v>>8)-want, want-int(v>>8)) <= 16 }; !near(r, 20) || !near(g, 40) || !near(b, 200) {
		t.Errorf("the background became %d %d %d", r>>8, g>>8, b>>8)
	}
}

// Noise does not compress, so this clip only fits with fewer frames and colors.
func TestEncodeGIF_FitsAnUpload(t *testing.T) {
	var movi bytes.Buffer
	random := rand.New(rand.NewPCG(1, 2))
	for range gifFrames {
		img := stdimage.NewRGBA(stdimage.Rect(0, 0, gifSide, gifSide))
		for i := range img.Pix {
			img.Pix[i] = uint8(random.Uint32())
		}
		var raw bytes.Buffer
		if err := jpeg.Encode(&raw, img, nil); err != nil {
			t.Fatal(err)
		}
		movi.WriteString("00dc")
		_ = binary.Write(&movi, binary.LittleEndian, uint32(raw.Len()))
		movi.Write(raw.Bytes())
		movi.Write(make([]byte, raw.Len()%2))
	}
	raw, err := encodeGIF(slices.Concat([]byte("RIFF....AVI movi"), movi.Bytes()))
	if err != nil || len(raw) > maxGIFBytes {
		t.Fatalf("got %d bytes, %v", len(raw), err)
	}
	if out, err := gif.DecodeAll(bytes.NewReader(raw)); err != nil || out.Delay[0] != 12 {
		t.Errorf("got %v", err)
	}
}

func TestEncodeGIF_RefusesDamagedClips(t *testing.T) {
	good := testClip(t, 8, 32)
	big := bytes.Clone(good)
	binary.LittleEndian.PutUint32(big[bytes.Index(big, []byte("00dc"))+4:], 1<<31)
	for name, clip := range map[string][]byte{
		"empty": nil, "not a clip": []byte("<html>"), "no frames": []byte("RIFF....AVI movi"),
		"cut short": good[:60], "size past the end": big, "too large": testClip(t, 4, gifSide+16),
	} {
		if _, err := encodeGIF(clip); !errors.Is(err, errBadClip) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// EAI_TEST_CLIP points at a real clip of sd-server, to look at the result.
func TestEncodeGIF_RealClip(t *testing.T) {
	path := os.Getenv("EAI_TEST_CLIP")
	if path == "" {
		t.Skip("EAI_TEST_CLIP not set")
	}
	clip, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := encodeGIF(clip)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes in %v", len(out), time.Since(start))
	if err := os.WriteFile(strings.TrimSuffix(path, ".avi")+".gif", out, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGIFs_UsesOneEngineStart(t *testing.T) {
	var calls []string
	var jobs []map[string]any
	clip := base64.StdEncoding.EncodeToString(testClip(t, 9, 32))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"engines": map[string]any{"sd": hostbridge.EngineStatus{
			Installed: true, Files: []string{videoModel, videoEncoder, videoDecoder, "loras/" + videoLoRA}}}})
	})
	mux.HandleFunc("POST /v1/engines/sd/proxy/sdcpp/v1/vid_gen", func(w http.ResponseWriter, r *http.Request) {
		var job map[string]any
		_ = json.NewDecoder(r.Body).Decode(&job)
		calls, jobs = append(calls, "generate"), append(jobs, job)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "j", "status": "completed", "result": map[string]any{"b64_json": clip}})
	})
	mux.HandleFunc("POST /v1/engines/sd/stop", func(w http.ResponseWriter, _ *http.Request) { calls = append(calls, "stop") })
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	ctrl := admission.NewController(2)
	a := NewBridgeAdapter(hostbridge.New(ts.URL, "token"), ctrl, func(context.Context) error { return nil })

	var got []int
	err := a.GIFs(t.Context(), []string{"a fox", "an owl"}, nil, func(i int, raw []byte) error {
		if http.DetectContentType(raw) == "image/gif" {
			got = append(got, i)
		}
		return nil
	})
	if err != nil || !slices.Equal(got, []int{0, 1}) || !slices.Equal(calls, []string{"generate", "generate", "stop"}) {
		t.Fatalf("got %v, %v after %v", got, err, calls)
	}
	if jobs[1]["prompt"] != "an owl" || jobs[1]["output_format"] != "avi" || jobs[1]["video_frames"] != float64(gifFrames) || jobs[1]["width"] != float64(gifSide) {
		t.Errorf("submitted %v", jobs[1])
	}
	laneIsFree(t, ctrl)
}
