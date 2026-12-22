package image

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"

	"github.com/eminentai/eminentai-local/internal/hostbridge"
)

// ErrNoVideo is safe to show to the user.
var ErrNoVideo = errors.New("video generation is not set up yet. Run bash host/engines.sh video, then ./.start.sh --build.")

// Video clips are portrait, at the model's native size. The distilled LoRA needs only four steps.
const (
	videoWidth, videoHeight = 480, 832
	videoFPS                = 16
	videoFrames             = 5*videoFPS + 1 // the model works in steps of four frames plus one
	videoSteps              = 4
	maxVideoBytes           = 40 << 20

	videoModel   = "diffusion_models/wan2.1_t2v_1.3B_fp16.safetensors"
	videoEncoder = "text_encoders/umt5-xxl-encoder-Q4_K_S.gguf"
	videoDecoder = "vae_approx/taew2_1.safetensors" // the full decoder does not fit in 16 GB
	videoLoRA    = "wan_self_forcing_1.3B.safetensors"
)

// VideoEngine makes short clips as WebM files.
type VideoEngine interface {
	CanVideo(ctx context.Context) bool
	Video(ctx context.Context, prompt string, onProgress func(Progress)) ([]byte, error)
}

// CanVideo reports whether every file of the video model is present.
func (a *SDServerAdapter) CanVideo(ctx context.Context) bool {
	if a.bridge == nil {
		return false
	}
	engines, err := a.bridge.Engines(ctx)
	if err != nil {
		return false
	}
	st := engines[hostbridge.EngineImages]
	for _, f := range []string{videoModel, videoEncoder, videoDecoder, "loras/" + videoLoRA} {
		if !slices.Contains(st.Files, f) {
			return false
		}
	}
	return st.Installed
}

// Video draws a clip from the prompt. It holds the GPU for minutes; ctx cancels the job.
func (a *SDServerAdapter) Video(ctx context.Context, prompt string, onProgress func(Progress)) ([]byte, error) {
	if !a.CanVideo(ctx) {
		return nil, ErrNoVideo
	}
	body := map[string]any{
		"model":  modelChoice{Recipe: "wan21-t2v", Models: map[string]string{"diffusion_model": videoModel, "t5xxl": videoEncoder, "tae": videoDecoder}},
		"lora":   []map[string]any{{"path": videoLoRA, "multiplier": 1}},
		"prompt": prompt, "width": videoWidth, "height": videoHeight, "video_frames": videoFrames, "fps": videoFPS,
		"sample_params": map[string]any{"sample_steps": videoSteps, "sample_method": "lcm", "flow_shift": 8, "guidance": map[string]any{"txt_cfg": 1}},
		// Decoding all frames at once needs far more memory than the Mac has.
		"vae_tiling_params": map[string]any{"enabled": true, "temporal_tiling": true, "tile_size_w": 256, "tile_size_h": 256,
			// Short windows with little overlap smear the picture and double moving subjects.
			"extra_tiling_args": "temporal_tile_frames=12,temporal_tile_overlap=4"},
		"output_format": "webm",
	}
	var done job
	t := newTracker(videoSpans, 1, onProgress)
	err := a.withEngine(ctx, t, func() (err error) {
		done, err = a.run(ctx, "/sdcpp/v1/vid_gen", body, maxVideoBytes*4/3+64<<10, t)
		return err
	})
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
