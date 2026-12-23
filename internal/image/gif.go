package image

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	stdimage "image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"slices"
)

// A GIF is a short square clip of the video model.
const (
	gifSide      = 480
	gifFrames    = 2*videoFPS + 1
	gifFade      = 6 // frames at the end that fade into the start, so that the loop does not jump
	maxGIFFrames = 128
	maxGIFBytes  = 6 << 20 // what the page can store as an upload
)

var errBadClip = errors.New("sd-server returned a clip that could not be read")

// GIFs draws one looping GIF per prompt and passes each on as soon as it is ready. Like Generate, it
// loads the engine once for the whole set. An error from onGIF ends the job.
func (a *SDServerAdapter) GIFs(ctx context.Context, prompts []string, onProgress func(Progress), onGIF func(int, []byte) error) error {
	if !a.CanVideo(ctx) {
		return ErrNoVideo
	}
	t := newTracker(videoSpans, max(len(prompts), 1), onProgress)
	return a.withEngine(ctx, t, func() error {
		for i, prompt := range prompts {
			t.next(i)
			clip, err := a.clip(ctx, clipJob(prompt, gifSide, gifSide, gifFrames, "avi"), t)
			if err != nil {
				return err
			}
			out, err := encodeGIF(clip)
			if err != nil {
				return err
			}
			if err := onGIF(i, out); err != nil {
				return err
			}
		}
		return nil
	})
}

// clip runs one video job and returns its file. The caller holds the GPU lane.
func (a *SDServerAdapter) clip(ctx context.Context, body map[string]any, t *tracker) ([]byte, error) {
	done, err := a.run(ctx, "/sdcpp/v1/vid_gen", body, maxVideoBytes*4/3+64<<10, t)
	if err != nil {
		return nil, err
	}
	if done.Result == nil || done.Result.B64JSON == "" {
		return nil, errors.New("sd-server completed the job without a video")
	}
	clip, err := base64.StdEncoding.DecodeString(done.Result.B64JSON)
	if err != nil {
		return nil, fmt.Errorf("decode sd-server video: %w", err)
	}
	if len(clip) > maxVideoBytes {
		return nil, fmt.Errorf("sd-server video size %d is out of bounds", len(clip))
	}
	return clip, nil
}

// encodeGIF turns the clip into a looping GIF. The clip comes from our own engine, not from an upload.
func encodeGIF(avi []byte) ([]byte, error) {
	var frames []*stdimage.RGBA
	for _, raw := range aviFrames(avi) {
		size, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err != nil || size.Width < 1 || size.Height < 1 || size.Width > gifSide || size.Height > gifSide {
			return nil, errBadClip
		}
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, errBadClip
		}
		frame := stdimage.NewRGBA(stdimage.Rect(0, 0, size.Width, size.Height))
		draw.Draw(frame, frame.Rect, img, img.Bounds().Min, draw.Src)
		if len(frames) > 0 && frame.Rect != frames[0].Rect {
			return nil, errBadClip
		}
		frames = append(frames, frame)
	}
	if len(frames) < 2 {
		return nil, errBadClip
	}
	frames = loop(frames)

	// Every frame is stored almost whole, so a clip with a lot of movement or grain can need fewer of
	// them, or fewer colors.
	for _, try := range []struct{ step, colors int }{{1, 256}, {2, 256}, {2, 48}} {
		pal := paletteOf(frames, try.colors)
		index := newColorIndex(pal)
		out := gif.GIF{Config: stdimage.Config{ColorModel: pal, Width: frames[0].Rect.Dx(), Height: frames[0].Rect.Dy()}}
		for i := 0; i < len(frames); i += try.step {
			out.Image = append(out.Image, index.paletted(frames[i]))
			out.Delay = append(out.Delay, 100*try.step/videoFPS)
		}
		var buf bytes.Buffer
		if err := gif.EncodeAll(&buf, &out); err != nil {
			return nil, fmt.Errorf("encode gif: %w", err)
		}
		if buf.Len() <= maxGIFBytes {
			return buf.Bytes(), nil
		}
	}
	return nil, errors.New("the clip has too much detail for a GIF: try a simpler scene")
}

// aviFrames returns the JPEG frames of an AVI file, which refer to avi. A damaged file gives fewer frames.
func aviFrames(avi []byte) [][]byte {
	at := bytes.Index(avi, []byte("movi"))
	if at < 0 || !bytes.HasPrefix(avi, []byte("RIFF")) {
		return nil
	}
	var out [][]byte
	for rest := avi[at+4:]; len(rest) >= 8 && string(rest[:4]) == "00dc" && len(out) < maxGIFFrames; {
		size := uint64(binary.LittleEndian.Uint32(rest[4:8]))
		if size > uint64(len(rest)-8) {
			break
		}
		out = append(out, rest[8:8+size])
		rest = rest[min(uint64(len(rest)), 8+size+size%2):] // chunks start at even positions
	}
	return out
}

// loop mixes the last frames into the first ones, so that the end meets the start. The mixed frames come
// last in the result, because the first frame is also the still preview.
func loop(frames []*stdimage.RGBA) []*stdimage.RGBA {
	fade := min(gifFade, len(frames)/3)
	keep := len(frames) - fade
	for i := range fade {
		in, tail := frames[i].Pix, frames[keep+i].Pix
		share := (i + 1) * 256 / (fade + 1) // of the first frames, growing
		for p := range in {
			in[p] = uint8((int(in[p])*share + int(tail[p])*(256-share)) >> 8)
		}
	}
	return slices.Concat(frames[fade:keep], frames[:fade])
}

// bucket is a color with 5 bits per channel, which is as fine as the palette search needs.
func bucket(r, g, b uint8) int { return int(r>>3)<<10 | int(g>>3)<<5 | int(b>>3) }

type weighted struct {
	c [3]uint8
	n int
}

// paletteOf picks up to n colors for all frames together by median cut. One palette for the whole clip
// keeps still areas from flickering.
func paletteOf(frames []*stdimage.RGBA, n int) color.Palette {
	var counts [1 << 15]int
	for _, f := range frames {
		for p := 0; p < len(f.Pix); p += 4 {
			counts[bucket(f.Pix[p], f.Pix[p+1], f.Pix[p+2])]++
		}
	}
	var all []weighted
	for i, count := range counts {
		if count > 0 {
			mid := func(v int) uint8 { return uint8(v&31<<3 | 4) }
			all = append(all, weighted{[3]uint8{mid(i >> 10), mid(i >> 5), mid(i)}, count})
		}
	}
	boxes := [][]weighted{all}
	for len(boxes) < n {
		at, channel, most := -1, 0, 0
		for i, box := range boxes {
			if ch, score := spread(box); score > most {
				at, channel, most = i, ch, score
			}
		}
		if at < 0 {
			break // every color has its own box
		}
		box := boxes[at]
		slices.SortFunc(box, func(a, b weighted) int { return cmp.Compare(a.c[channel], b.c[channel]) })
		total, half, cut := 0, 0, 1
		for _, w := range box {
			total += w.n
		}
		for i := range len(box) - 1 {
			if half += box[i].n; half*2 >= total {
				cut = i + 1
				break
			}
			cut = i + 1
		}
		boxes[at] = box[:cut]
		boxes = append(boxes, box[cut:])
	}
	pal := make(color.Palette, 0, len(boxes))
	for _, box := range boxes {
		var sum [3]int
		total := 0
		for _, w := range box {
			for ch := range sum {
				sum[ch] += int(w.c[ch]) * w.n
			}
			total += w.n
		}
		pal = append(pal, color.RGBA{uint8(sum[0] / total), uint8(sum[1] / total), uint8(sum[2] / total), 255})
	}
	return pal
}

// spread finds the channel in which a box differs most, and how much splitting it there would help.
func spread(box []weighted) (channel, score int) {
	if len(box) < 2 {
		return 0, 0
	}
	total := 0
	low, high := box[0].c, box[0].c
	for _, w := range box {
		total += w.n
		for ch := range w.c {
			low[ch], high[ch] = min(low[ch], w.c[ch]), max(high[ch], w.c[ch])
		}
	}
	for ch := range low {
		if s := int(high[ch] - low[ch]); s > int(high[channel]-low[channel]) {
			channel = ch
		}
	}
	width := int(high[channel] - low[channel])
	return channel, width * width * (1 + total/64)
}

// colorIndex remembers the nearest palette entry of each bucket.
type colorIndex struct {
	pal     color.Palette
	nearest [1 << 15]int16
}

func newColorIndex(pal color.Palette) *colorIndex {
	x := &colorIndex{pal: pal}
	for i := range x.nearest {
		x.nearest[i] = -1
	}
	return x
}

// bayer spreads the rounding error in a fixed pattern. Unlike error diffusion it does not crawl between
// frames, and it compresses better.
var bayer = [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}

func (x *colorIndex) paletted(f *stdimage.RGBA) *stdimage.Paletted {
	out := stdimage.NewPaletted(f.Rect, x.pal)
	width := f.Rect.Dx()
	for i := range out.Pix {
		shift := bayer[i/width&3][i%width&3] - 7
		at := func(ch int) uint8 { return uint8(min(max(int(f.Pix[i*4+ch])+shift, 0), 255)) }
		r, g, b := at(0), at(1), at(2)
		key := bucket(r, g, b)
		if x.nearest[key] < 0 {
			x.nearest[key] = int16(x.pal.Index(color.RGBA{r&^7 | 4, g&^7 | 4, b&^7 | 4, 255}))
		}
		out.Pix[i] = uint8(x.nearest[key])
	}
	return out
}
