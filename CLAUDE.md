# gengoya — repo notes

Agent-facing image + video + music + speech CLI. Doctrine matches sibling tools `fibery` and `gl`:
token-lean stdout (**paths** only); human/agent status on stderr.

Video keeps that doctrine honest with a poster frame: an agent cannot `Read` an
mp4, so every clip ships a `<clip>-poster.png` contact sheet whose path is
printed after the clip's. Never "fix" video output by dropping the poster.

## Sources of truth

- **[`SPEC.md`](SPEC.md)** — build contract / product decisions
- **[`cmd/skill.md`](cmd/skill.md)** — agent-facing CLI reference (embedded; `gengoya skill`)
- **[`README.md`](README.md)** — user-facing install/usage

Any CLI surface change (commands, flags, output contract, models) **must** update
`cmd/skill.md` and `README.md`.

## Layout

```
main.go
cmd/           cobra commands (one file per command) + skill.md
               video.go / jobs.go / poster.go / videoout.go = the video surface
               lipsync.go = `gengoya lipsync` (rides submitVideo in video.go) + keep-audio merge
internal/
  config/      ~/.gengoya/<profile>/config.yaml, GENGOYA_HOME
  registry/    embedded registry.yaml + Lookup/Validate (image + kind: video|music|speech)
  client/      HTTP (300s, 429/5xx backoff, verbose redaction); DoBinary for video bytes
  provider/    OpenAI + Gemini behind Provider; Veo + Omni + Runway behind VideoProvider
               (omni.go; GeminiVideo routes by model / "interactions/" operation prefix;
               runway.go = Runway Dev, operation "runway/tasks/<uuid>"; a job routes to its
               provider by the name on its record via cmd/root.go videoProviderFor)
               audio.go (Lyria music + Gemini TTS on the Gemini struct) + wav.go
               cmd/music.go / speak.go / audio.go = the music + speech surface
  jobs/        detached video job records (~/.gengoya/<profile>/jobs/*.json)
  lipsync/     pure keep-audio alignment (energy envelopes, speech edges) + ffmpeg argv builders
```

## Conventions

- Module: `github.com/iamnikolie/gengoya`
- Mandatory `--config` / `GENGOYA_CONFIG` (no default profile)
- Provider request-build / response-parse are pure functions (unit-tested, no network)
- Errors wrap as `pkg.Method: %w`
- `make test` / `make vet` must stay green (CI: `.github/workflows/ci.yml`, gofmt + vet + test -race on Linux and macOS)
- **Model ids and their caps/prices are data** (`registry.yaml`), never Go constants —
  this now covers video `resolutions` / `durations` / `price_per_sec` too

## Model catalogue re-verified 2026-12-11

- **Veo is gone from the Gemini API** (all `veo-3.1*-generate-preview` 404 since
  2026-10-22). Registry entries removed; `omni-flash` is the video default. Veo
  provider code, `--negative`/`--person`/`--detach` and `jobs` stay (Vertex GA
  Veo or an aggregator could reuse the start → poll → download seam — Runway Dev
  now is that aggregator); Veo-shaped validation tests run on
  `internal/registry/testdata/veo.yaml`. The aliases `veo-3.1` / `veo-3.1-fast` in
  the embedded registry are **Runway's**, not Gemini's.
- `omni-flash` → `gemini-omni-1.2-flash` (GA 2026-11-05): 3–15 s, $12/1M video
  out (was $17.50). 12 s @360p live = $0.29. 1.1 routes to 1.2 since 2026-12-03.
- OpenAI: `gpt-image-1`, `-1-mini`, `-1.5` no longer listed → removed.
  `gpt-image-2.6-flare` / `-sunburst` added (same token prices as 2.5); flare 2.6
  is the default. Live-rendered 1024 low.
- Gemini: `nano-banana-3` (default) and `nano-banana-2.1` added, $30/1M image out
  (1K $0.0336) — half Nano Banana 2's price. Both live-rendered at 1K. NB3's 8K
  upscale tier not wired.
- How to re-verify: `GET /v1/models` (OpenAI) and `GET /v1beta/models` (Gemini)
  with the profile keys; a dead id 404s on `GET /v1beta/models/<id>`.

## Model catalogue re-verified 2026-09-16

- OpenAI shipped `gpt-image-2.5-flare` / `-sunburst`: cheaper than `gpt-image-2`
  at equal quality, two extra steps (`xhigh`, `max`) above `high`, and working
  `--background transparent`. `flare` is now the OpenAI default.
- **The OpenAI quality-enum error string is stale** on every model — it names
  only `low/medium/high/auto` while `xhigh`/`max` validate fine. Check quality
  support against the docs table, never against that message.
- Nano Banana 2 and Nano Banana Pro went GA; registry api_ids dropped `-preview`.
  A dead Gemini id 404s on `generateContent`; a live one answers 400 to a bad
  `imageConfig.imageSize`, which probes it for free.
- Veo is unchanged: still the 3.1 family, still preview-only ids.

## Video gotchas (live-verified 2026-08-02)

- The published Veo REST samples are **wrong** in two places; unit tests pin the
  working shapes. `durationSeconds` must be a **number** (docs show a string), and
  image inputs use flat `{"bytesBase64Encoded","mimeType"}` — `inlineData` is
  rejected outright. See SPEC §12.5 before touching `BuildVeoRequest`.
- No Veo is served on the Gemini API any more (veo-2/3 off 2026-06-30, 3.1
  previews off 2026-10-22). Verify with `curl -H "x-goog-api-key: $KEY" .../v1beta/models` before adding one.
- Video billing is per output second → its own cost guard ($1.00, not $0.50).

## Omni video gotchas (live-verified 2026-10-04)

- `gemini-omni-1.1-flash` uses `POST /v1beta/interactions`, not predictLongRunning.
  `response_format.duration` must be a Duration **string** (`"3s"`); `"3"`/`3` →
  `Invalid input at 'response_format'`. Range 3–15s on 1.2 (3–10s on 1.1).
- Default path is ONE blocking POST (clip inline in `steps[].content[]`); `Omni.Start`
  parks the result so Poll needs no GET. `--detach` is refused for Omni: a
  background interaction can't be read back with an API key (`GET /interactions/{id}`
  → "Multiple authentication credentials received", header or query alike;
  non-background GETs work) — detaching billed a clip that could never be fetched.
- Cost = actual usage (`cost_source: usage`); tokens/s measured: 360p 1,931,
  720p 5,792, 1080p 8,688. 4k never run live. See SPEC §13, RESEARCH §12.
- `Redact` once logged `x-goog-api-key` unredacted under `--verbose` (value-only
  match, new-style `AQ.` keys); fixed — redact the whole `name: value` line.

## Runway gotchas (live-verified 2026-12-11)

Built from Runway's OpenAPI reference + pricing page, then run live on every model
(one cheap clip each, ~$3.50 total): `wan-3` 480p 3s $0.15, `kling-4-flash` 3s $0.29,
`seedance-2.5-flash` 480p 4s $0.52 (also with `--image`), `seedance-2.5` 480p 4s $0.80,
`veo-3.1-fast` 720p 4s $0.60, `kling-4` 720p 3s $0.48; `--detach` + `jobs fetch` on
`wan-3`. `SUCCEEDED` carries `cost.credits` and it matched the registry estimate every
time. Latency 35-160 s. SPEC §15, RESEARCH §15.

- Key `providers.runway.api_key` / `RUNWAYML_API_SECRET`; `Authorization: Bearer` +
  required `X-Runway-Version: 2024-11-06`. The key goes **only** to
  `api.dev.runwayml.com`; `output[0]` is an expiring CDN URL fetched with no credential
  at all (`Runway.Download`; https only). Task ids are validated as uuids before they
  are joined into a URL (`RunwayTaskID`), like Veo's `keyedURL`.
- Body is a union keyed by `model`; **only the schema's own fields are valid**, so
  everything model-specific is registry data (`ratios`, `frame_ratios`, `image_positions`,
  `ref_field`, `negative_prompt`, `min_cost`) and `BuildRunwayRequest` sends nothing else.
  No audio/seed/draft/outputFormat/hdr is ever sent.
- Endpoint: `image_to_video` with a first frame or Seedance/Wan `--ref`; else
  `text_to_video`. Kling `--ref` without `--image` must use `text_to_video` +
  `references` (its `image_to_video` demands a first frame).
- Kling 4 `image_to_video` only takes `ratio: auto_720p|auto_1080p|auto_4k` and its
  `promptImage` is `array of unknown`: first frame goes in as a bare string, `--last-frame`
  is refused. Wan keyframes must use `auto_*` too. `frame_ratios` carries those; the
  aspect then follows the frame and `--aspect` draws a stderr note.
- Seedance 2.5 / Flash duration is 4-30 s (live 400 messages; not in the schema). Kling 4 `4k` has
  no published price → left out of the registry. Veo prompt cap is 1000 chars (API-side).
- THROTTLED/PENDING/RUNNING = still waiting; poll floor 5 s (`Runway.MinPoll`);
  FAILED/CANCELLED carry `failureCode` + `failure`. `POST` is `DoOnce` (never re-sent on
  5xx). Realized cost = `cost.credits/100`, `cost_source: usage`.
- Minimum charges (Seedance $0.80, Flash $0.52, Kling 4 Flash $0.29) are `min_cost` and
  feed the estimate + $1 guard. Kling 4 prices are **list** (the 20% promo ended 2026-11-30).

## Lip-sync gotchas (live-verified 2026-12-11)

- `gengoya lipsync` = Runway `happywan` / `happywan_prime` in **reference mode**:
  `image_to_video`, `promptImage: [{uri}]` (no `position`), `referenceAudio: [{type:"audio",uri}]`
  data URIs (`audio/wav|mpeg|mp4|flac|aac` by extension), integer `duration`, explicit `ratio`.
  Reference mode cannot mix with keyframes. The model flag is registry data (`audio_ref: true`);
  the default model is `lipsync_defaults.runway`. Audio length range = the model's `durations`
  (2-45 s), read via `registry.DurationRange`; duration = `ceil(audio s)`.
- Live runs (beagle 1440x2560 jpeg, 3.58 s 24 kHz mono WAV, 4 s): 480p 9:16 223 s / 20 credits
  / 480x854; 720p 9:16 194 s (200 s wall) / 40 credits / 720x1280 h264 + 24 kHz mono aac. Latency
  ~3-4 min; plan on `--detach`.
- **Output audio is the model's re-voicing**, not the input file: waveform corr 0.06; the energy
  envelope matches at +330 / +530 / +610 ms in the three HappyWan-like clips measured (corr 0.39 /
  0.60 / 0.76). The model also speaks the line ~15-20% slower (speech span 3.2 s in, 3.8-3.9 s
  out) and its first ~600 ms can carry non-line sound. That is why `--keep-audio` exists. Never
  claim the clip carries the supplied voice. A single offset is therefore a compromise; a
  time-stretch (`atempo`) of the original would fit the mouth better but changes the voice speed
  (not done; decide before adding).
- keep-audio (`cmd/lipsync.go` `mergeOriginalAudio`, `internal/lipsync`): search +-1000 ms. The
  envelope lag alone is chance-level on a few seconds of speech (unrelated synthetic pairs reach
  0.3-0.6), so a lag is trusted if corr >= `strongCorr` 0.65, or corr >= `minCorr` 0.30 **and** it
  agrees with the speech onset and end of both tracks; a peak within 30 ms of the window edge is
  never trusted. A first version required edge agreement always and rejected the live 0.76 clip
  (the model's lead-in sound blurs the onset) - do not re-tighten without real clips. Thresholds:
  synthetic bursts + 4 real clips only. A weak match falls back to offset 0 with a stderr note;
  any failure keeps the model's audio (the paid clip is never lost) and prints `audio=model`.
- `jobs fetch` applies `--keep-audio` from the job record (`keep_audio_from` = absolute audio
  path, must still exist). `audio` / `audio_offset_ms` on the record feed the status line / JSON.
- One-of-two-speakers steering via `--prompt` is not verified.

## Music + speech gotchas (live-verified 2026-10-04)

- Both ride `generateContent` on the Gemini key; the Interactions API also serves
  Lyria but adds nothing. SPEC §14, RESEARCH §13.
- **Lyria WAV is a docs lie**: `responseFormat.audio.mimeType:"audio/wav"` is a 400,
  `"AUDIO_WAV"` is accepted and *still returns MP3* (also via Interactions) — and
  bills. `lyria-3.5` `formats` is `[mp3]`; never re-add `wav` without a live check.
  Clip/Pro are 44.1 kHz stereo, not the documented 48 kHz.
- Lyria has no duration/negative/seed field; `--duration` is prompt text only (asked
  60 s, got 70 s). Response text is lyrics / timed lyrics / `[[A0]]` structure
  markers, not always first; `<instrumental>` alone = no lyrics.
- Gemini 3.8 TTS unary returns a **complete WAV** (24 kHz mono s16le); the docs'
  "wrap raw PCM yourself" is the 3.1-preview/streaming behaviour. gengoya passes
  RIFF through and wraps `audio/L16` only if it ever shows up. `sampleRate` in
  `responseFormat` is ignored (16 kHz request → 24 kHz).
- Multi-speaker needs **exactly 2** speakers (API 400 otherwise). A bad voice name is
  a bare `400 Request contains an invalid argument` — voices are free-form (prebuilt,
  Extended Library ids like `ar-eg-advisor-11`, `voice_…`), so they are not validated
  client-side. Names are case-insensitive.
- TTS audio tokens measured **~32/s**, docs say 25. Cost is read from `usageMetadata`;
  introductory rates end 2026-12-31 (they double) — bump the registry on 2027-01-01.

## Deferred

- **ElevenLabs speech provider + voice clone** — planned, waiting on the owner's key
  and recordings; tasks in [`TODO-elevenlabs.md`](TODO-elevenlabs.md).
- **Voice design / replication / `GET /v1beta/voices`** — a designed `voice_…` id
  already works in `--voice`; no create/list command yet.
- **Gemini Interactions API for images** — stay on `generateContent` (Omni video only).
- **Gemini request output mime** (`imageConfig.outputMimeType`) — not supported on
  consumer Gemini API; filenames still follow response `mimeType`.
- **OpenAI video (Sora 2)** — API shuts down 2026-09-24, no replacement. Do not
  implement; revisit only if OpenAI ships a successor with a public API.
- **`nano-banana-pro` at 4K** — added from the published price card ($0.24/img),
  not from a live 4K render.
