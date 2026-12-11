# gengoya — agent skill reference

Agent-facing image-, video-, music- and speech-generation CLI (named after Francisco Goya). Same
doctrine as `fibery` and `gl`: the agent runs `gengoya <cmd>` from Bash and reads
**token-lean stdout**.

## Output contract (critical)

The CLI writes files to disk and prints their **absolute paths** to stdout
(one per line). The agent then `Read`s each path — Claude Code / Cursor render
images natively. **Bytes never go through stdout or the model context.**

- **stdout** — absolute path(s), one per line (or one JSON object with `--json`)
- **stderr** — status, one line per artifact:
  - image: `model=… id=… size=… quality=… cost≈$… ms=…` + optional `revised_prompt="…"`
  - video: `model=… id=… res=… dur=…s aspect=… cost≈$… ms=…`
  - video polling: `job=<id> running|done t=<seconds>s` while waiting
  - music/speech: `model=… id=… fmt=… bytes=… [dur=…s] [voice=…] cost≈$… (usage|registry) ms=…`
- Exit non-zero on provider errors (error body on stderr)

**Video is the exception an agent must know about:** an `.mp4` cannot be `Read`.
So `gengoya video` also writes a **PNG contact sheet** (`<clip>-poster.png`) next
to the clip and prints its path on the following line. Read the poster, not the
mp4. No ffmpeg on PATH → no poster (stderr note), clip still written.

**Music and speech** write audio files; an agent cannot listen, so verify with
`ffprobe -v error -show_entries stream=codec_name,sample_rate,channels,duration -of default=nw=1 <path>`.
`music` prints the audio path, then (when the model returned lyrics / timed lyrics /
song structure) a `<name>.txt` path — **Read the .txt** to see what was sung.

## Config (mandatory)

Every command except `skill` / `--help` / `version` requires `--config <name>`
(or `GENGOYA_CONFIG`). There is **no default profile**.

```bash
gengoya config init --config myproj
gengoya config show --config myproj
```

Profile path: `~/.gengoya/<name>/config.yaml` (mode `0600`, re-applied on every
`config init`; a group/world-readable file draws a stderr warning). `<name>` is a
plain directory name — no `/`, `\` or `..`. Override base with `GENGOYA_HOME`
(tests). `config init` reads keys without echo when stdin is a terminal.

```yaml
default_provider: openai
default_model: gpt-image-2.6-flare  # optional
providers:
  openai:
    api_key: sk-...
  gemini:
    api_key: AIza...
  runway:                # video only (Runway Dev API key)
    api_key: key_...
```

Key resolution: config file → `OPENAI_API_KEY` / (`GEMINI_API_KEY` then
`GOOGLE_API_KEY`) / `RUNWAYML_API_SECRET`. `config show` lists all three, masked.

Optional whole-file registry override: `~/.gengoya/<name>/registry.yaml`.

## Commands

### generate

```bash
gengoya generate "a red cube on white" --config myproj
gengoya generate "logo mark" --config myproj --model nano-banana-3 --out /tmp --name logo
gengoya generate "hero" --config myproj -n 2 --quality high --json
```

### edit

Leading args are input images; **last** arg is the prompt (≥1 image + prompt).

```bash
gengoya edit ./photo.png "remove the background" --config myproj
gengoya edit a.png b.png "merge into one scene" --config myproj --mask mask.png
```

`--mask` is OpenAI's dedicated mask field (PNG + alpha). Gemini receives the mask
as an extra image part (no dedicated mask API).

### video

Text-to-video (and image-to-video) from two providers, picked by the model alias
(`--model` infers it; no `--model` = `omni-flash`, Gemini):

- **gemini** — Omni 1.2 Flash (Gemini key). One blocking request (~15-45 s;
  `--detach` is refused for it). **Veo is gone from the Gemini API** (shut down
  2026-10-22, 404 since); the Gemini-Veo-only flags stay in the CLI but no Gemini
  registry model uses them.
- **runway** — Seedance 2.5, Kling 4, Wan 3 and Veo 3.1 behind one Runway Dev key
  (`--model seedance-2.5`, …). Async task: gengoya polls (≥5 s apart), downloads
  the clip and prints its path; `--detach` works. Live-verified 2026-12-11 — see
  "Runway models" below. HappyWan lip-sync has its own command, `gengoya lipsync`.

```bash
gengoya video "a red paper boat in a rain puddle" --config myproj --out /tmp
gengoya video "pan across the scene" --config myproj --image first.png --name pan
gengoya video "close on the dress" --config myproj --ref dress.png --ref model.png
gengoya video "waves at dusk" --config myproj --resolution 1080p --duration 12 --json
gengoya video "marble on a track" --config myproj --model omni-flash --resolution 360p --duration 3
gengoya video "make the marble blue" --config myproj --model omni-flash --edit <job_id>
gengoya video "a fox in snow" --config myproj --model seedance-2.5-flash --duration 5
gengoya video "rain on a window" --config myproj --model veo-3.1-fast --negative "text, watermark"
gengoya video "animate" --config myproj --model kling-4 --image first.png --ref hero.png
```

Video-only flags:

| Flag | Default | Meaning |
|---|---|---|
| `--image <path>` | (none) | First frame → image-to-video |
| `--last-frame <path>` | (none) | Final frame → interpolation (**requires `--image`**) |
| `--ref <path>` | (none) | Reference image for subject/style; repeatable, per-model cap (**Omni, Seedance, Kling, Wan; not Runway Veo**) |
| `--negative "<text>"` | (none) | Negative prompt (**Gemini Veo and Runway `veo-3.1*` only**; error elsewhere) |
| `--resolution 360p\|480p\|720p\|1080p\|4k` | `720p` (model's first) | Per model; see the tables below |
| `--duration <n>` | `5` where allowed, else the smallest | Per model: Omni `3..15`, Seedance `4..15`, Kling 4 `3..30`, Kling 4 Flash `3..20`, Wan 3 `2..30`, Veo `4\|6\|8` |
| `--aspect <ratio>` | first declared (`16:9`) | Omni/Veo `16:9\|9:16`; Seedance `16:9 9:16 1:1 4:3 3:4 21:9`; Kling `16:9 9:16 1:1 21:9`; Wan `16:9 9:16 1:1 4:3 3:4`. Ignored (stderr note) when a first frame fixes the aspect (Kling 4, Wan keyframes) |
| `--person allow_all\|allow_adult` | (omit) | `personGeneration` (**Gemini Veo only**; error on Runway) |
| `--edit <mp4\|id>` | (none) | **Omni only.** Edit/extend: a prior interaction id / `job_id` (stateful, verified) or a local mp4 ≤10 s (inline upload; **not available in the EEA, Switzerland or the UK** per Google's limitations — the API answers `content_blocked`; editing clips Omni generated works everywhere) |
| `--delivery inline\|uri` | auto | **Omni only** (error on Runway). inline ≤720p, `files/` uri for 1080p/4k |
| `--detach` | false | **Runway and Gemini Veo; refused for Omni.** Start the job, print the operation name, exit |
| `--poll-interval <dur>` | `10s` | Operation poll cadence |
| `--timeout <dur>` | `15m` | Give up waiting (`0` = no limit) |
| `--poster-frames <n>` | `4` | PNG contact sheet next to the clip (`0` = off; `1` = single frame) |

stdout is the clip path then the poster path; `-n` must be 1 (one clip per
request).

Constraint errors are raised **before** the API call, e.g.
`resolution 1080p requires --duration 8 (got 4)` or
`duration "5" not allowed for this model; allowed: 8, 6, 4`.

#### Picking a video model

| Alias | Provider | Resolutions | Duration | Audio | Billing |
|---|---|---|---|---|---|
| `omni-flash` (default, `gemini-omni-1.2-flash`) | gemini | 360p/720p/1080p/4k | 3–15 (any int) | always | tokens: ~$0.023/s 360p, $0.070/s 720p, $0.104/s 1080p, $0.209/s 4k |
| `seedance-2.5` (`seedance2_5`) | runway | 480p/720p/1080p/4k | 4–30 | default on | $0.20 / 0.30 / 0.68 / 1.10 per s; **min $0.80** per clip |
| `seedance-2.5-flash` (`seedance2_5_flash`) | runway | 480p/720p | 4–30 | default on | $0.13 / 0.20 per s; **min $0.52** per clip |
| `kling-4` (`kling_4`) | runway | 720p/1080p | 3–30 | always | $0.157 / 0.235 per s (list; the promo ended 2026-11-30) |
| `kling-4-flash` (`kling_4_flash`) | runway | 720p | 3–20 | always | $0.094 per s; **min $0.29** per clip |
| `wan-3` (`wan3`) | runway | 480p/720p/1080p | 2–30 | model default | $0.05 / 0.10 / 0.20 per s |
| `veo-3.1` (`veo3.1`) | runway | 720p/1080p | 4, 6, 8 | default on | $0.40 per s |
| `veo-3.1-fast` (`veo3.1_fast`) | runway | 720p/1080p | 4, 6, 8 | default on | $0.15 per s |
| `happywan` | runway | 480p/720p/1080p | 2–45 | from `--audio` | $0.05 / 0.10 / 0.20 per s; **lip-sync only** (`gengoya lipsync`) |
| `happywan-prime` (`happywan_prime`) | runway | 480p/720p/1080p | 2–45 | from `--audio` | $0.068 / 0.14 / 0.28 per s; lip-sync only |

Runway: 1 credit = $0.01. The default model for `--provider runway` (no `--model`) is `seedance-2.5-flash`.
A default 5 s `seedance-2.5` clip ($1.50) trips the $1 confirm guard on a TTY (agents are never prompted).

720p is Omni's native output; 1080p/4k are upscaled. No square format (`16:9` / `9:16` only). Audio is always generated.

Omni notes: 360p is the cheap draft tier (3 s ≈ $0.08, 12 s ≈ $0.29 live). `--negative` and `--person`
error (put negations in the prompt). `--image` alone is the first frame; add
`--last-frame` to interpolate; `--ref` images and `--image` cannot be mixed. Edits
chain: each result is a new interaction, so `--edit <job_id>` of an edit works too.
To *extend*, prompt it ("Extend this video, the camera keeps panning") together
with `--edit` (not live-tested). `--detach` is refused for Omni (a background
interaction cannot be fetched with an API key); just wait the ~15-45 s. Omni job ids are hashed to
≤64 chars; `jobs status/fetch` accept them like any other.

#### Runway models (`provider: runway`)

Key: `providers.runway.api_key` or `RUNWAYML_API_SECRET`. Sent only to
`api.dev.runwayml.com` (bearer; redacted in `--verbose`); the expiring output URLs
are a CDN and are downloaded with **no credentials**. Flags are checked **before**
any request, per the model's schema in the registry:

| Flag | Wire (Runway) |
|---|---|
| prompt | `promptText` (required; Veo caps it at 1000 chars) |
| *(no `--image`/`--ref`)* | `POST /v1/text_to_video` |
| `--image` | `image_to_video`; first frame. Veo/Seedance/Wan/Kling-Flash: `promptImage: [{uri, position:first}]`; Kling 4: bare string |
| `--last-frame` | adds `{uri, position:last}`; **Veo, Seedance, Wan only** (error on Kling 4 / Kling 4 Flash) |
| `--ref` | **Seedance, Wan**: `promptImage` entries without `position` (`image_to_video`; cannot be mixed with `--image`/`--last-frame` → error). **Kling 4 / Flash**: `references` (beside `--image` on `image_to_video`, or alone on `text_to_video`). **Veo**: error (no reference images) |
| `--negative` | `negativePrompt` (Veo only; error elsewhere) |
| `--resolution` + `--aspect` | the model's `ratio` string, from registry data (e.g. Seedance 720p 16:9 = `1280:720`). With a first frame Kling 4 uses `auto_720p`/`auto_1080p` and Wan keyframes `auto_*` (aspect follows the frame) |
| `--duration` | `duration` (integer) |
| `--person`, `--edit`, `--delivery` | error — Gemini-only |

Audio, seed, draft and output format are never sent (each model's default:
audio on). `--detach` prints `runway/tasks/<uuid>`; `jobs status|fetch` take that
or the job id (the uuid) and route to Runway by the provider on the job record.
Status: `PENDING`/`THROTTLED`/`RUNNING` keep waiting; `FAILED`/`CANCELLED` exit
non-zero with `failureCode` and `failure`. Cost: the pre-call estimate is
`max(duration × $/s, min)`; after success the real `cost.credits/100` is reported
(`cost_source: "usage"`). Kling 4 `4k` is not offered (Runway publishes no price).

`--json` payload:

```json
{"videos": [{"path": "/tmp/waves.mp4", "poster": "/tmp/waves-poster.png",
             "bytes": 2064105, "mime": "video/mp4"}],
 "model": "omni-flash", "api_id": "gemini-omni-1.2-flash",
 "provider": "gemini", "resolution": "720p", "duration_seconds": "8",
 "aspect": "16:9", "operation": "models/…/operations/<id>", "job_id": "<id>",
 "state": "fetched", "cost_estimate_usd": 0.8, "cost_source": "registry",
 "elapsed_ms": 34696}
```

With `--detach` the same object comes back with `"videos": []` and
`"state": "pending"` — read `operation` / `job_id` from it. Plain (non-`--json`)
stdout prints just the operation name.

### lipsync

Make the character in a still image speak a recorded line. Runway HappyWan in
reference mode: the image and the audio go in as references, the clip comes out
with the mouth moving to the audio. Same output contract as `video` (clip path,
then poster path on stdout; status line with the real cost on stderr; `--json`
the same shape plus `audio` / `audio_offset_ms`).

```bash
gengoya lipsync --image frame.jpg --audio line.wav --config myproj --out clips --name 03
gengoya lipsync --image frame.jpg --audio line.wav --keep-audio --resolution 720p \
  --prompt "Only the bulldog on the left speaks." --config myproj --out clips --name 03 --yes
gengoya lipsync --image frame.jpg --audio line.mp3 --config myproj --detach   # then: jobs fetch
```

| Flag | Meaning |
|---|---|
| `--image` | the character frame (JPEG, PNG, WebP); required |
| `--audio` | the line: wav, mp3, m4a, flac or aac, **2-45 s**; required |
| `--prompt` | text appended to the built-in prompt; use it to say which character speaks |
| `--model` | `happywan` (default) or `happywan-prime` (dearer tier) |
| `--resolution` | `480p` / `720p` (default) / `1080p` |
| `--aspect` | `9:16` (default), `16:9`, `1:1` (also `4:3`, `3:4`, `21:9`) |
| `--keep-audio` | put the original audio back into the clip (see below); needs ffmpeg |
| `--detach`, `--poll-interval`, `--timeout`, `--poster-frames`, `--out`, `--name`, `--json`, `--yes` | as in `video` |

- **Duration follows the audio**: `ceil(audio seconds)`; audio under 2 s or over 45 s
  is an error before any request. WAV length is read from the header (no ffmpeg);
  other formats need ffprobe.
- **Cost** = duration x per-second price (`happywan` 480p $0.05/s, 720p $0.10/s,
  1080p $0.20/s; prime $0.068 / $0.14 / $0.28). The $1 guard applies: a 10 s 720p
  clip ($1.00) is under it, 11 s is not. Real cost comes from `cost.credits`.
- **Latency is long**: about 4 minutes at 480p (a 4 s clip took 194-223 s). Use `--detach`
  and `jobs fetch` for batches; `jobs fetch` applies `--keep-audio` (it is stored on
  the job record, with the audio file's absolute path, which must still exist).
- Works on **non-human faces** (a dog, verified live 2026-12-11).
- **The audio in the clip is not your file.** The model re-voices the line (waveform
  correlation with the original 0.06; only the energy envelope matches, about 0.37 at
  a ~300 ms offset). If the exact voice matters, pass `--keep-audio`.
- **`--keep-audio`**: after download, decode both tracks to mono 8 kHz, compare their
  loudness envelopes over +-1000 ms (10 ms steps), and mux the original audio onto the
  copied video stream (AAC 192k, padded or cut to the clip length; the original is
  silent where the model's track ran ahead). A lag is trusted when the correlation is
  strong (>= 0.65), or >= 0.30 **and** it agrees with where speech starts and ends in
  both tracks; otherwise offset 0 is used and stderr says so. Typical live offsets:
  +330..+610 ms (the model starts the line late and speaks it ~15-20% slower, so one
  offset is a compromise at the far end of the line). The status line prints
  `audio=original offset=<ms>ms`, or `audio=model` when the merge failed (a failure
  never loses the paid clip). One output file.
- Two characters in the frame, one speaks: steer with `--prompt` ("the one on the left
  speaks"). Not verified yet.
- The request is `POST /v1/image_to_video`, `promptImage: [{uri}]` (no `position`),
  `referenceAudio: [{type: audio, uri}]` as data URIs; reference mode cannot mix with
  `--image`/`--last-frame` keyframes.
- The built-in prompt: "Image 1 shows the character. The character speaks the line
  from Audio 1, mouth moving in exact lip sync with Audio 1. Use Audio 1 as the
  dialogue track, unchanged. Static camera." plus your `--prompt`.

### music

Lyria via the Gemini key. One track per call (`-n` must be 1).

```bash
gengoya music "upbeat indie-pop, handclaps, summer road trip" --config myproj --out /tmp
gengoya music "lo-fi beat, Rhodes, 82 BPM" --model lyria-3-clip-preview --instrumental --config myproj
gengoya music "warm acoustic ballad" --lyrics-file lyrics.txt --duration 90 --config myproj
gengoya music "score for this scene" --image still.png --config myproj --json
```

| Flag | Default | Meaning |
|---|---|---|
| `--model` | `lyria-3.5` | `lyria-3.5` ($0.08, full song ~1-2 min), `lyria-3-clip-preview` ($0.04, always 30 s — iterate here first), `lyria-3-pro-preview` ($0.08, legacy) |
| `--instrumental` | false | Appends "Instrumental only, no vocals." (exclusive with lyrics) |
| `--lyrics "<text>"` / `--lyrics-file <path>` | (none) | Own lyrics under a `Lyrics:` header; use `[Verse]`/`[Chorus]` tags. Write them in the language you want sung |
| `--duration <sec>` | (model decides) | **Prompt hint only** (60 asked, 70 got); refused for the 30 s clip model |
| `--image <path>` | (none) | Image-to-music; repeatable, max 10 |

No `--negative`, `--seed`, `--format wav` (not honoured by the API) or tempo flags:
put BPM, key, instruments and mood in the prompt. Output is `.mp3`, 44.1 kHz stereo.
`--json`: `{"audio":[{"path","lyrics","bytes","mime"}],"model","api_id","cost_estimate_usd","cost_source":"registry","elapsed_ms"}`.
Latency: clip ~9-15 s, song ~25-30 s. Prompts naming real artists or copyrighted
lyrics get blocked (error carries `blockReason`).

### speak

Gemini 3.8 TTS via the Gemini key. Writes a 24 kHz mono 16-bit **WAV**.

```bash
gengoya speak "Welcome back." --voice Puck --style "warm, unhurried" --config myproj
gengoya speak --file article.txt --model gemini-3.8-flash-lite-tts --config myproj
echo "Привіт, світе" | gengoya speak - --config myproj
gengoya speak --file script.txt --speaker Joe=Puck --speaker Jane=Kore --config myproj
```

| Flag | Default | Meaning |
|---|---|---|
| text arg / `--file <path>` / stdin (`-`, or piped with no arg) | required | The verbatim transcript (cap ~8k tokens, no chunking) |
| `--model` | `gemini-3.8-flash-tts` | or `gemini-3.8-flash-lite-tts` (cheaper, fewer languages) |
| `--voice <v>` | `Kore` | Prebuilt name (Puck, Zephyr, Charon, Fenrir, Leda, Aoede, Sulafat, …; case-insensitive), an Extended Voice Library id, or a `voice_…` id. Unknown name = bare HTTP 400 |
| `--style "<direction>"` | (none) | Sustained delivery ("whispered urgently", "speaking slowly"); sent as `speech_metadata.style`, not read aloud |
| `--speaker Name=Voice` | (none) | Dialogue; give **exactly two**. Script lines `Name: text` or `Name [style]: text`; unmarked lines continue the previous turn |

Inline tags inside the text: `<laugh> <sigh> <cough> <breath> <short pause> <long pause>`
(English tags even in non-English text). Language is auto-detected (Russian/Ukrainian
verified). `--sample-rate` does not exist (API ignores it). Cost is real usage
(`cost_source: "usage"`): ~$0.002 per 7 s on flash, ~$0.0008 per 4 s on lite.
`--json` adds `voice`, `speakers`, `usage`, and `duration_seconds` per file.

### jobs (detached video)

`--detach` records the job under `~/.gengoya/<profile>/jobs/<id>.json` (prompt,
model, resolution, output dir, cost estimate) and prints the operation name.

```bash
op=$(gengoya video "long shot of a storm" --config myproj --detach --out /tmp)
gengoya jobs list --config myproj
gengoya jobs status "$op" --config myproj      # single poll: pending|done|failed
gengoya jobs fetch "$op" --config myproj       # wait, download, write, print paths
```

`jobs status`/`jobs fetch` take a job id **or** a full operation name
(`models/…/operations/<id>`, `interactions/<id>`, `runway/tasks/<uuid>`). `fetch`
reuses the recorded settings unless `--out` / `--name` / `--poster-frames`
override them, and an already-fetched job re-prints its recorded paths without
re-downloading. `fetch` also honours `--poll-interval` / `--timeout`. A `lipsync --keep-audio` job is merged with the original audio at fetch time.

`jobs status` prints the state on stdout and **exits non-zero when the job
failed** (the provider message goes to stderr) — poll it in a loop and check the
exit code, don't grep the text. `jobs list` reads local records only: it works
without an API key.

### models

```bash
gengoya models --config myproj
gengoya models --config myproj --kind video     # image|video|music|speech
gengoya models --config myproj --json
```

### skill / version

```bash
gengoya skill
gengoya version
```

## Persistent flags

| Flag | Default | Meaning |
|---|---|---|
| `--config <name>` | `$GENGOYA_CONFIG` | **Required.** Profile under `~/.gengoya/<name>/` |
| `--provider openai\|gemini\|runway` | profile default | Override provider (`runway` = video only) |
| `--model <alias>` | provider default | Registry alias; infers provider |
| `--out <dir>` | `.` | Output directory (created if missing) |
| `--name <base>` | slug from prompt | Basename (no extension) |
| `-n <count>` | `1` | Number of images |
| `--size <WxH\|auto\|1K\|2K\|4K\|512>` | model default | OpenAI: WxH/`auto`. Gemini: WxH aliases or `1K`/`2K`/`4K`/`512` → `imageConfig` |
| `--aspect <ratio>` | (none) | Gemini only (`1:1`, `16:9`, `9:16`, …). With `--size auto` → aspect + `1K` |
| `--quality low\|medium\|high\|xhigh\|max\|auto` | model default | OpenAI only; ignored for Gemini (stderr note). `xhigh`/`max` are **gpt-image-2.5/2.6 only** |
| `--format png\|jpeg\|webp` | `png` | OpenAI `output_format`. Gemini: not sent (API has no request mime); file ext follows response mime |
| `--background auto\|transparent\|opaque` | (omit) | OpenAI only. `transparent` works on the gpt-image-2.5/2.6 models (png/webp); **unsupported on gpt-image-2** |
| `--compression 0..100` | (omit) | OpenAI jpeg/webp only |
| `--moderation auto\|low` | (omit) | OpenAI only |
| `--json` | false | JSON object on stdout instead of path lines |
| `--verbose` | false | Dump request/response (keys redacted) to stderr |
| `--yes` | false | Skip TTY cost confirmation (> $0.50 images/music/speech, > $1.00 video) |

Image-only flags (`--size`, `--quality`, `--format`, `--background`,
`--compression`, `--moderation`) are ignored by `video`; `-n` must be 1 there, and for
`music` / `speak` as well (`--aspect`/`--size`/`--quality` ignored; `--format` only
validated for `music`, whose only format is mp3).

`--model` vs `--provider`: if both set and disagree → exit 1. If only `--provider`,
use that provider's registry default model. If neither, use profile defaults.

### Size mapping (Gemini)

| `--size` | `imageConfig` |
|---|---|
| `auto` (no `--aspect`) | omitted (API default ~1K) |
| `1024x1024` | `1:1` + `1K` |
| `2048x2048` | `1:1` + `2K` |
| `3840x2160` | `16:9` + `4K` |
| `1536x1024` / `1024x1536` | `3:2` / `2:3` + `1K` |
| `2K` + optional `--aspect` | that token + aspect (default `1:1`) |

`nano-banana-2-lite` / legacy `nano-banana`: **1K only**. stderr `size=` is measured WxH when decodable.

## Filenames

- `--name foo` → `foo.<ext>`; with `-n 2` → `foo-1.<ext>`, `foo-2.<ext>`
- Without `--name` → `<slug>-<8hex>.<ext>` (slug ≈ first 6 prompt words)
- Extension follows actual mime (`image/jpeg` → `.jpeg`), not blindly `--format`
- Video: `<base>.mp4` plus `<base>-poster.png` beside it
- Collisions append ` (n)` before the extension

## Cost

Images: pre-call guard uses `n * price_per_img`. After the call, OpenAI cost
prefers `usage` token rates from the registry (`cost_source: "usage"` in
`--json`); otherwise falls back to `price_per_img`. Gemini always uses registry
per-image. Guard threshold **$0.50**.

Video: the pre-call estimate is `duration × price_per_sec`, floored at the model's
minimum charge (Runway: Seedance $0.80 / Flash $0.52, Kling 4 Flash $0.29). After the
call the cost is the provider's own figure, `cost_source: "usage"` (stderr line,
`--json` `cost_estimate_usd`): Omni recomputes it from the response usage (billed per
token, $12/1M video out); Runway reports `cost.credits/100` (1 credit = $0.01).

- Video guard threshold **$1.00**. A 15 s 1080p Omni clip is ~$1.56.

Music: flat per song/clip ($0.08 / $0.04 / $0.08), `cost_source: "registry"`.
Speech: real token usage (text in $0.50/1M; audio out $9.00/1M flash, $6.00/1M lite,
~32 audio tokens per second) with `cost_source: "usage"`. Those token rates are
introductory **through 2026-12-31**, then double. Both are far below the $0.50 guard.

The guards only prompt when stdout is a **TTY**; non-TTY (the agent case) never
prompts — the cost is reported on stderr instead. `--yes` skips the prompt.

## Deferred

- Request-side output mime (`outputMimeType`) —
  consumer generateContent does not support request mime today. (The Interactions
  API is used for Omni video only; Gemini images stay on generateContent.)
- **Voice design / replication** (`POST /v1beta/voices`), streaming TTS, long-text
  chunking, Lyria RealTime — not implemented. A designed `voice_…` id works in `--voice`.
- **OpenAI video (Sora 2)** — deliberately not implemented: the Videos API and
  all `sora-2*` models shut down **2026-09-24** with no announced replacement.
- **Veo** — shut down on the Gemini API 2026-10-22; GA Veo lives on Vertex/Agent
  Platform (GCP project auth), not wired.

## Models (embedded registry)

Image — OpenAI: `gpt-image-2.6-flare` (default), `gpt-image-2.6-sunburst`,
`gpt-image-2.5-flare`, `gpt-image-2.5-sunburst`, `gpt-image-2`  
Image — Gemini: `nano-banana-3` (default), `nano-banana-2.1`, `nano-banana-pro`, `nano-banana-2`, `nano-banana-2-lite`, `nano-banana`  
Video — Gemini (Omni, Interactions API): `omni-flash` (`gemini-omni-1.2-flash`, default)  
Music — Gemini (Lyria): `lyria-3.5` (default), `lyria-3-clip-preview`, `lyria-3-pro-preview`  
Speech — Gemini (TTS): `gemini-3.8-flash-tts` (default), `gemini-3.8-flash-lite-tts`  

Picking an OpenAI model: `gpt-image-2.6-flare` for everything by default — same
token price as 2.5, ~50% faster, better layouts; far cheaper than `gpt-image-2` at
equal quality (1K high: $0.053 vs $0.211). Reach for `gpt-image-2.6-sunburst` when an
**edit** has to land exactly; it costs the same per token and only trades latency.
`xhigh` and `max` exist on the 2.5/2.6 models only.

Picking a Gemini model: `nano-banana-3` (default) — newest and, at $0.034 @1K, half
the price of `nano-banana-2`; `nano-banana-pro` for dense text/brand work.

Run `gengoya models --config <name> [--kind video|music|speech]` for api_id, ops, and price
notes. Image prices are rough; Omni's real cost is read from the response usage.

## Agent workflow

```bash
# image: 1) generate  2) Read the path  3) optionally edit
path=$(gengoya generate "flat icon of a fox" --config myproj --out /tmp --name fox)
gengoya edit "$path" "add a soft shadow" --config myproj --out /tmp --name fox-shadow

# video: the poster is what you Read; the mp4 is the deliverable
gengoya video "the fox icon comes alive and blinks" --config myproj \
  --image "$path" --out /tmp --name fox-clip
# → /tmp/fox-clip.mp4
#   /tmp/fox-clip-poster.png   ← Read this one

# music + speech: Read the lyrics .txt; ffprobe the audio
gengoya music "folk song about cats avoiding puddles" --config myproj --out /tmp --name cats
# → /tmp/cats.mp3
#   /tmp/cats.txt   ← lyrics / structure
gengoya speak "Hello there" --config myproj --out /tmp --name hello   # → /tmp/hello.wav

```
