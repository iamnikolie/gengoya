# gengoya

Agent-facing image-, video-, music- and speech-generation CLI (OpenAI + Gemini; Gemini
Omni and Runway's Seedance / Kling / Wan / Veo for video, Lyria for music, Gemini TTS for
speech). Named after Francisco Goya.

Writes files to disk and prints **absolute paths** on stdout so agents can
`Read` them. Status and cost go to stderr.

Video adds one twist: an agent cannot `Read` an mp4, so every clip also gets a
PNG contact sheet next to it (`<clip>-poster.png`, needs `ffmpeg`) whose path is
printed on the next line. That is the frame an agent looks at.

## Install

**Homebrew:**

```bash
brew trust iamnikolie/tap   # Homebrew 6 refuses untrusted third-party taps
brew tap iamnikolie/tap
brew install iamnikolie/tap/gengoya
```

**Prebuilt binary** from [Releases](https://github.com/iamnikolie/gengoya/releases)
(macOS, Linux, Windows; amd64/arm64), or **from source** (Go 1.24+):

```bash
go install github.com/iamnikolie/gengoya@latest
# or, in a checkout:
make install   # builds ./gengoya and symlinks ~/.local/bin/gengoya
```

Video poster frames need `ffmpeg` on `PATH` (optional; without it clips are
still saved). You bring your own OpenAI, Gemini and/or Runway API keys, and every call
is billed to them.

**Agent skill:** `gengoya skill` prints the full agent reference — put it where
your agent loads skills or paste it into its instructions.

## Quick start

```bash
gengoya config init --config myproj
gengoya models --config myproj
gengoya generate "a red cube on white" --config myproj --out /tmp
gengoya video "a red paper boat in a rain puddle" --config myproj --out /tmp
```

`config init` asks for keys without echoing them and writes the profile at mode
0600. A profile name is a plain directory name (no `/` or `..`).

`--config <name>` (or `GENGOYA_CONFIG`) is **required** on every command except
`skill` / `version` / help. Profile lives at `~/.gengoya/<name>/config.yaml`.

## Commands

| Command | Purpose |
|---|---|
| `gengoya generate "<prompt>"` | text → image(s) |
| `gengoya edit <image>... "<prompt>"` | image edit (+ optional `--mask`) |
| `gengoya video "<prompt>"` | text/image → video (Gemini Omni by default; Runway models via `--model`); `--edit` revises a clip (Omni) |
| `gengoya lipsync --image f.jpg --audio line.wav` | character image + audio → lip-synced clip (Runway HappyWan); `--keep-audio` restores your original audio |
| `gengoya jobs list` / `status` / `fetch` | detached video jobs |
| `gengoya music "<prompt>"` | text/image → song or 30 s clip (Lyria, Gemini key) |
| `gengoya speak "<text>"` | text → WAV speech, 1 voice or 2-speaker dialogue (Gemini TTS) |
| `gengoya models` | resolved registry table (`--kind image\|video\|music\|speech`) |
| `gengoya config init` / `show` | write / inspect profile |
| `gengoya skill` | embedded agent reference (SSOT) |
| `gengoya version` | version string |

Common flags: `--provider`, `--model`, `--out`, `--name`, `-n`, `--size`,
`--aspect` (Gemini), `--quality`, `--format`, `--background` / `--compression` /
`--moderation` (OpenAI), `--json`, `--verbose`, `--yes`.

`--size` is OpenAI `WxH`/`auto`, or Gemini `WxH` aliases / `1K`/`2K`/`4K`.
Gemini resolution is sent as `generationConfig.imageConfig` (`aspectRatio` +
`imageSize`). File extensions follow the response mime type.

## Image models

**OpenAI:** `gpt-image-2.6-flare` (default), `gpt-image-2.6-sunburst`,
`gpt-image-2.5-flare`, `gpt-image-2.5-sunburst`, `gpt-image-2` (the gpt-image-1
family is no longer served). 2.6 keeps 2.5's token prices and is ~50% faster. The
2.5/2.6 pairs are the current generation: arbitrary `WxH` (multiples of 16, ≤ 3840/edge), two
extra quality steps `xhigh` and `max` above `high`, and working
`--background transparent` — which `gpt-image-2` never supported. Both 2.5
models bill at the same token rate, so quality-for-quality they cost the same;
`flare` is the fast one, `sunburst` trades latency for edit precision. At 1K,
`high` is $0.053 and `max` $0.211 — `max` is exactly what `gpt-image-2 high`
used to cost, which makes 2.5 a straight price cut at every step below it.

**Gemini:** `nano-banana-3` (default, $0.034 @1K / $0.050 @2K / $0.113 @4K),
`nano-banana-2.1` (same price), `nano-banana-pro` ($0.134 @1K–2K, $0.24 @4K),
`nano-banana-2` ($0.067 @1K), `nano-banana-2-lite` ($0.0336, 1K only),
`nano-banana` (legacy). `--quality` is ignored here; size comes from `imageConfig`.

`gengoya models --config <name>` prints the resolved table with api_ids and
price notes.

## Video

```bash
# text → video (waits, downloads, prints clip + poster paths)
gengoya video "waves at dusk" --config myproj --out /tmp --name waves

# image → video, first frame from a still
gengoya video "slow push in" --config myproj --image cat.png --out /tmp

```

Video flags: `--image`, `--last-frame`, `--ref`, `--negative` (Gemini Veo and Runway Veo
only), `--resolution`, `--duration`, `--aspect`, `--person` (Gemini Veo only), `--edit`
and `--delivery` (Omni only), `--detach` (Runway and Gemini Veo; refused for Omni),
`--poll-interval`, `--timeout`, `--poster-frames`. A flag the chosen model cannot take is
rejected before any request.

**Gemini Omni 1.2 Flash** (`omni-flash`, the default; api id `gemini-omni-1.2-flash`)
runs on the Interactions API. Same Gemini key.
`--resolution 360p|720p|1080p|4k` (default 720p; 1080p/4k upscaled), `--duration 3..15` (default 5),
`--aspect 16:9|9:16`, `--image` (+ `--last-frame` for first/last-frame
interpolation), `--ref` (up to 6, not combinable with `--image`). Billed per
token (about $0.023/s @360p, $0.070/s @720p, $0.104/s @1080p, $0.209/s @4k — the figure
printed is the **actual** cost from the response usage). Audio is included.
Every `video` call is stored server-side; edit a previous result by id:

```bash
gengoya video "a violin player on a stage" --model omni-flash --resolution 360p --json  # note job_id
gengoya video "make the violin invisible" --model omni-flash --resolution 360p --edit <job_id>
gengoya video "make the mirror ripple" --model omni-flash --edit clip.mp4   # local <=10s mp4 — not available in the EEA, Switzerland or the UK (Google limitation)
```

Omni is one blocking request (about 15-45 s). `--detach` is refused for it:
background interactions cannot be fetched back with an API key, so the clip
would be billed and never downloadable.

**Veo** was shut down on the Gemini API on 2026-10-22; Google names Omni 1.2 as
the replacement. The Gemini-Veo-only flags (`--person`) remain but no Gemini registry
model uses them. Omni's aspect is `16:9` or `9:16` — **no square**.

**Runway models** run behind one Runway Dev key (`providers.runway.api_key` or
`RUNWAYML_API_SECRET`); `--model` picks them and infers the provider. Live-verified
2026-12-11 (RESEARCH §15.4).

| Model | Resolutions | Duration (s) | $/s (incl. audio) | Min per clip |
|---|---|---|---|---|
| `seedance-2.5` | 480p 720p 1080p 4k | 4-30 | 0.20 / 0.30 / 0.68 / 1.10 | $0.80 |
| `seedance-2.5-flash` | 480p 720p | 4-30 | 0.13 / 0.20 | $0.52 |
| `kling-4` | 720p 1080p | 3-30 | 0.157 / 0.235 (list) | |
| `kling-4-flash` | 720p | 3-20 | 0.094 | $0.29 |
| `wan-3` | 480p 720p 1080p | 2-30 | 0.05 / 0.10 / 0.20 | |
| `veo-3.1` / `veo-3.1-fast` | 720p 1080p | 4, 6, 8 | 0.40 / 0.15 | |
| `happywan` / `happywan-prime` | 480p 720p 1080p | 2-45 | 0.05 / 0.10 / 0.20 (prime 0.068 / 0.14 / 0.28) | lip-sync only |

```bash
gengoya video "a fox in fresh snow" --config myproj --model seedance-2.5-flash --duration 5
gengoya video "rain on a window" --config myproj --model veo-3.1-fast --negative "text, watermark"
gengoya video "the two of them, walking" --config myproj --model kling-4 --ref a.png --ref b.png
gengoya video "long shot of a storm" --config myproj --model wan-3 --detach   # prints runway/tasks/<uuid>
```

Default resolution is 720p, default duration 5 s where the model allows it (Veo: 4).
`--image` is the first frame; `--last-frame` works on Veo, Seedance and Wan. `--ref`
works on Seedance and Wan (cannot be mixed with `--image`) and Kling; Veo takes none.
The reported cost is Runway's own (`cost.credits / 100`) once the task succeeds.

**Lip-sync** (`gengoya lipsync`, Runway HappyWan): the character in a still image
speaks a recorded line.

```bash
gengoya lipsync --image frame.jpg --audio line.wav --config myproj --out clips --name 03
gengoya lipsync --image frame.jpg --audio line.wav --keep-audio --resolution 720p \
  --prompt "Only the bulldog on the left speaks." --config myproj --out clips --name 03
```

The clip is `ceil(audio seconds)` long (audio must be 2-45 s; wav, mp3, m4a, flac, aac),
default 720p 9:16, about 4 minutes at 480p; works on non-human faces. The model
re-voices the line, so the audio inside the clip is its rendering, not your file;
`--keep-audio` puts the original back with ffmpeg, aligned by the loudness envelope
(needs `ffmpeg` on `PATH`). Output contract and `--detach` / `jobs fetch` match `video`.

All constraint violations are rejected before the API call.

Billing is **per output second**, so the cost guard for video trips at $1.00
rather than the $0.50 image threshold (TTY only — an agent is never prompted).

OpenAI video is deliberately absent: the Sora 2 Videos API shuts down
2026-09-24 with no announced replacement.

## Music and speech

Both run on the Gemini key. Output is a file path on stdout; status and cost on stderr.

```bash
# music: song with generated lyrics (writes <name>.mp3 + <name>.txt with the lyrics)
gengoya music "upbeat indie-pop, handclaps, a summer road trip" --config myproj --out /tmp
# cheapest iteration: the fixed 30 s clip, instrumental
gengoya music "lo-fi beat, Rhodes chords, 82 BPM" --model lyria-3-clip-preview --instrumental --config myproj
# your own lyrics, a length hint, image-to-music
gengoya music "warm acoustic ballad" --lyrics-file lyrics.txt --duration 90 --config myproj
gengoya music "score for this scene" --image still.png --config myproj

# speech: single voice + delivery style; text from arg, --file, or stdin ("-")
gengoya speak "Welcome back." --voice Puck --style "warm, unhurried" --config myproj
echo "Привіт, світе" | gengoya speak - --model gemini-3.8-flash-lite-tts --config myproj
# two-speaker dialogue ("Name: text" / "Name [style]: text" lines)
gengoya speak --file script.txt --speaker Joe=Puck --speaker Jane=Kore --config myproj
```

**Music** (`lyria-3.5` default, $0.08/song; `lyria-3-clip-preview` 30 s, $0.04;
`lyria-3-pro-preview` $0.08): MP3 44.1 kHz stereo. Lyria has no duration, negative or
seed parameter, so `--instrumental`, `--lyrics` and `--duration` are folded into the
prompt (length is a loose hint). Up to 10 `--image` inputs.

**Speech** (`gemini-3.8-flash-tts` default, `gemini-3.8-flash-lite-tts` cheaper): WAV
24 kHz mono 16-bit, written with a proper header. Cost comes from the response usage
(about $0.002 per 7 s on flash). Exactly two speakers for dialogue. Inline tags like
`<laugh>`, `<sigh>`, `<short pause>` work inside the text; put sustained delivery in
`--style`. Introductory token prices run through 2026-12-31 and then double.

```bash
make build    # embeds git version via ldflags
gengoya version
make test && make vet
```

Full agent-oriented reference: `gengoya skill` (also [`cmd/skill.md`](cmd/skill.md)).

Live bake-off / smoke numbers and model notes: [`RESEARCH.md`](RESEARCH.md).

## Config

```yaml
default_provider: openai
default_model: gpt-image-2.6-flare
providers:
  openai:
    api_key: sk-...
  gemini:
    api_key: AIza...
  runway:                # video only
    api_key: key_...
```

Env fallbacks: `OPENAI_API_KEY`, `GEMINI_API_KEY` / `GOOGLE_API_KEY`, `RUNWAYML_API_SECRET`.  
`GENGOYA_HOME` overrides `~/.gengoya` (for tests). Drop a `registry.yaml` in the
profile dir to replace the embedded model registry.

## Develop

```bash
make test
make vet
make build
```

## License

MIT. Not affiliated with OpenAI, Google or Runway; model names and APIs belong to them.
