package image

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/eminentai/eminentai-local/internal/hostbridge"
)

// Both errors are safe to show to the user.
var (
	ErrNotSetUp     = errors.New("image generation is not set up yet. Run host/engines.sh, then ./.start.sh.")
	ErrUnknownModel = errors.New("that image model is not installed: run host/engines.sh")
	ErrCannotEdit   = errors.New("that image model cannot change a photo: choose FLUX.2 Klein 4B")
)

// Model is one image model a user can choose.
type Model struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Hint  string `json:"hint"`
	Steps int    `json:"-"`
	Edits bool   `json:"edits"` // can change a photo that is given with the prompt

	recipe    string
	diffusion string
	vae       string
}

const textEncoder = "text_encoders/Qwen3-4B-Q4_K_M.gguf" // shared by both models

// catalog lists the supported models, default first. host/engines.sh downloads the same files.
var catalog = []Model{
	{
		ID: "flux2-klein", Name: "FLUX.2 Klein 4B", Hint: "fast, can edit photos", Steps: 4, Edits: true, recipe: "flux2-klein-4b",
		diffusion: "diffusion_models/flux-2-klein-4b-Q4_0.gguf", vae: "vae/flux2-vae.safetensors",
	},
	{
		ID: "z-image-turbo", Name: "Z-Image Turbo", Hint: "slower, good with text and photos", Steps: 8, recipe: "z-image-turbo",
		diffusion: "diffusion_models/z_image_turbo-Q4_K.gguf", vae: "vae/ae.safetensors",
	},
}

// modelChoice selects a recipe and its files for one sd-server job.
type modelChoice struct {
	Recipe string            `json:"recipe"`
	Models map[string]string `json:"models"`
}

func (m Model) choice() *modelChoice {
	return &modelChoice{Recipe: m.recipe, Models: map[string]string{"diffusion_model": m.diffusion, "llm": textEncoder, "vae": m.vae}}
}

// Models lists the image models whose files are all present.
func (a *SDServerAdapter) Models(ctx context.Context) []Model {
	if a.bridge == nil {
		return []Model{{ID: "default", Name: "Image server", Hint: "model chosen by the server", Edits: true}}
	}
	engines, err := a.bridge.Engines(ctx)
	if err != nil {
		slog.Warn("image_engine_status_failed", "error", err)
		return nil
	}
	return installed(engines[hostbridge.EngineImages])
}

func installed(st hostbridge.EngineStatus) []Model {
	var out []Model
	for _, m := range catalog {
		if st.Installed && slices.Contains(st.Files, m.diffusion) && slices.Contains(st.Files, m.vae) && slices.Contains(st.Files, textEncoder) {
			out = append(out, m)
		}
	}
	return out
}

func pick(models []Model, id string) (Model, error) {
	if len(models) == 0 {
		return Model{}, ErrNotSetUp
	}
	for _, m := range models {
		if id == "" || m.ID == id {
			return m, nil
		}
	}
	return Model{}, ErrUnknownModel
}
