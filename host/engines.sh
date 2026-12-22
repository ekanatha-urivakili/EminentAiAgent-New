#!/usr/bin/env bash
# Sets up the native programs that run on this Mac next to Ollama: stable-diffusion.cpp for images and
# whisper.cpp for voice input. Every download is pinned and checked against its SHA-256 before use.
# Safe to run again: files that are already in place are skipped.
set -euo pipefail
cd "$(dirname "$0")/.."

usage() {
  cat <<'USAGE'
Usage: bash host/engines.sh [flux] [z-image] [voice] [video] [bridge]

  flux      FLUX.2 Klein 4B images        about 5.3 GB
  z-image   Z-Image Turbo images          about 6.7 GB
  voice     Whisper small, voice input    about 0.2 GB
  video     Wan 2.1 1.3B, 5 second clips, about 6.5 GB (not part of "all")
  bridge    only rebuild the host bridge, no downloads

With no arguments it sets up images and voice, about 9.7 GB (the two image models share a 2.5 GB file).
USAGE
}

want_flux=0 want_z=0 want_voice=0 want_video=0
[ $# -eq 0 ] && want_flux=1 want_z=1 want_voice=1
for arg in "$@"; do
  case "$arg" in
    flux) want_flux=1 ;;
    z-image) want_z=1 ;;
    voice) want_voice=1 ;;
    video) want_video=1 ;;
    bridge) ;;
    -h|--help) usage; exit 0 ;;
    *) echo "[ERROR] Unknown option: $arg" >&2; usage >&2; exit 1 ;;
  esac
done

if [ "$(uname -s)" != "Darwin" ] || [ "$(uname -m)" != "arm64" ]; then
  echo "[ERROR] The engines need a Mac with Apple silicon." >&2
  exit 1
fi

HOME_DIR="${ENGINE_HOME:-$HOME/Library/Application Support/EminentAI}"
MODELS="$HOME_DIR/models"
mkdir -p "$HOME_DIR/bin" "$MODELS/diffusion_models" "$MODELS/text_encoders" "$MODELS/vae" "$MODELS/vae_approx" "$MODELS/loras" "$MODELS/whisper"

sha() { shasum -a 256 "$1" | cut -d' ' -f1; }

# get URL FILE SHA256: resumes a partial download, and never puts an unverified file in place.
get() {
  local url="$1" file="$2" want="$3"
  if [ -f "$file" ]; then echo "  [OK] $(basename "$file") is already here"; return; fi
  echo "  [GET] $(basename "$file")"
  curl -fL --retry 5 --progress-bar -C - -o "$file.part" "$url"
  if [ "$(sha "$file.part")" != "$want" ]; then
    rm -f "$file.part"
    echo "[ERROR] $(basename "$file") does not match its checksum, so it was deleted. Run this again." >&2
    exit 1
  fi
  mv "$file.part" "$file"
}

HF=https://huggingface.co

if [ "$want_flux" -eq 1 ] || [ "$want_z" -eq 1 ] || [ "$want_video" -eq 1 ]; then
  echo "Image engine (stable-diffusion.cpp)"
  SD_BUILD=master-1284-a299e1b
  if [ "$(cat "$HOME_DIR/bin/sd-server.version" 2>/dev/null || true)" = "$SD_BUILD" ] && [ -x "$HOME_DIR/bin/sd-server" ]; then
    echo "  [OK] sd-server $SD_BUILD is already here"
  else
    work="$(mktemp -d)"
    trap 'rm -rf "$work"' EXIT
    get "https://github.com/leejet/stable-diffusion.cpp/releases/download/$SD_BUILD/sd-master-a299e1b-bin-Darwin-macOS-26.7.3-arm64.zip" \
      "$work/sd.zip" f7f37a544627500efeb797f95e76e35d6e8d97208fc5791f5566f47358d5be16
    unzip -q "$work/sd.zip" -d "$work/sd"
    # The server loads the library from its own folder.
    install -m 755 "$work/sd/libstable-diffusion.dylib" "$work/sd/sd-server" "$HOME_DIR/bin/"
    echo "$SD_BUILD" > "$HOME_DIR/bin/sd-server.version"
    echo "  [OK] sd-server $SD_BUILD installed"
  fi
fi

if [ "$want_flux" -eq 1 ] || [ "$want_z" -eq 1 ]; then
  get "$HF/unsloth/Qwen3-4B-GGUF/resolve/main/Qwen3-4B-Q4_K_M.gguf" "$MODELS/text_encoders/Qwen3-4B-Q4_K_M.gguf" \
    f6f851777709861056efcdad3af01da38b31223a3ba26e61a4f8bf3a2195813a
fi

if [ "$want_flux" -eq 1 ]; then
  echo "FLUX.2 Klein 4B"
  get "$HF/leejet/FLUX.2-klein-4B-GGUF/resolve/main/flux-2-klein-4b-Q4_0.gguf" "$MODELS/diffusion_models/flux-2-klein-4b-Q4_0.gguf" \
    d1023499ef3f2f82ff7c50e6778495195c1b6cc34835741778868428111f9ff4
  get "$HF/Comfy-Org/flux2-klein-4B/resolve/main/split_files/vae/flux2-vae.safetensors" "$MODELS/vae/flux2-vae.safetensors" \
    868fe7b343cc8f3a19dbcfcafbc3d5f888802be3f89bd81b65b3621a066ce8f3
fi

if [ "$want_z" -eq 1 ]; then
  echo "Z-Image Turbo"
  get "$HF/leejet/Z-Image-Turbo-GGUF/resolve/main/z_image_turbo-Q4_K.gguf" "$MODELS/diffusion_models/z_image_turbo-Q4_K.gguf" \
    14b375ab4f226bc5378f68f37e899ef3c2242b8541e61e2bc1aff40976086fbd
  get "$HF/Comfy-Org/z_image_turbo/resolve/main/split_files/vae/ae.safetensors" "$MODELS/vae/ae.safetensors" \
    afc8e28272cd15db3919bacdb6918ce9c1ed22e96cb12c4d5ed0fba823529e38
fi

if [ "$want_video" -eq 1 ]; then
  echo "Wan 2.1 1.3B video"
  get "$HF/Comfy-Org/Wan_2.1_ComfyUI_repackaged/resolve/main/split_files/diffusion_models/wan2.1_t2v_1.3B_fp16.safetensors" \
    "$MODELS/diffusion_models/wan2.1_t2v_1.3B_fp16.safetensors" be531024cd9018cb5b48c40cfbb6a6191645b1c792eb8bf4f8c1c6e10f924dc5
  get "$HF/city96/umt5-xxl-encoder-gguf/resolve/main/umt5-xxl-encoder-Q4_K_S.gguf" \
    "$MODELS/text_encoders/umt5-xxl-encoder-Q4_K_S.gguf" 4a3176f32fd70c0a335b4419fcbf8c86cc875e23498c0fc06f5b4aa0930889e0
  get "https://raw.githubusercontent.com/madebyollin/taehv/9055eee0391548d1787938d040a161cbe396bf98/safetensors/taew2_1.safetensors" \
    "$MODELS/vae_approx/taew2_1.safetensors" 04766eac0221b5390b985ae3fdcca652cbb4b1e8b82b28ea7ff89dfad1b1a93f
  get "$HF/Kijai/WanVideo_comfy/resolve/8260d429d19fd7a72304cad059160b95d843913f/LoRAs/Wan2_1_self_forcing_1_3B/Wan2_1_self_forcing_dmd_1_3B_lora_rank_32_fp16.safetensors" \
    "$MODELS/loras/wan_self_forcing_1.3B.safetensors" c873cfe2f60d77d6e7fb787ce3ba728e19fbb958f21bf5d5da0ddfe7c37649db
fi

if [ "$want_voice" -eq 1 ]; then
  echo "Voice input (whisper.cpp)"
  if [ -x "$HOME_DIR/bin/whisper-server" ] || command -v whisper-server >/dev/null 2>&1; then
    echo "  [OK] whisper-server is already here"
  elif command -v brew >/dev/null 2>&1; then
    brew install whisper.cpp
  else
    echo "[ERROR] Voice input needs whisper.cpp. Install Homebrew (https://brew.sh), then run this again." >&2
    exit 1
  fi
  get "$HF/ggerganov/whisper.cpp/resolve/main/ggml-small-q5_1.bin" "$MODELS/whisper/ggml-small-q5_1.bin" \
    ae85e4a935d7a567bd102fe55afc16bb595bdb618e11b2fc7591bc08120411bb
fi

echo "Host bridge"
# Go is not needed on the Mac. The project is mounted read-only and only the finished program comes out.
docker run --rm -v "$PWD":/src:ro -w /src -v "$HOME_DIR/bin":/out -v eminentai-go-cache:/go \
  -e GOCACHE=/go/cache -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=0 -e GOOS=darwin -e GOARCH=arm64 \
  golang:1.27-alpine go build -trimpath -ldflags='-s -w' -o /out/host-bridge.new ./cmd/host-bridge
mv "$HOME_DIR/bin/host-bridge.new" "$HOME_DIR/bin/host-bridge"
echo "  [OK] host-bridge built"
echo
echo "Done. Start the app with ./.start.sh"
