# TODO — ElevenLabs voice clone (speech provider)

Status 2026-10-20: not started. Waiting on the owner: API key + voice recordings.
Goal: narrate films in the owner's own voice in several languages
(first user: the klitovchenko.com studio film, EN v3 now, then PL / UA / RU / ES).

## What the owner brings
1. ElevenLabs account on a plan that allows Professional Voice Cloning (or Instant, to try first).
2. API key → `~/.gengoya/<profile>/` config (never in the repo, never in a commit).
3. Recordings: 1–3 min clean speech for Instant clone, 30+ min for Professional.
   Quiet room, one mic, no music, natural pace. One language is enough — the
   multilingual model speaks other languages in the cloned voice.

## What gets built
1. `internal/provider/elevenlabs.go` — speech provider beside Gemini TTS (SPEC §14.3):
   - `POST /v1/text-to-speech/{voice_id}` (model `eleven_multilingual_v2` or newer), output mp3/pcm → WAV via `WrapPCMAsWAV`.
   - `--voice` accepts an ElevenLabs `voice_id`; `--lang` passes `language_code`.
   - Cost from characters (registry `price_per_1k_chars`); same stderr line as §14.4.
2. Registry entries (`kind: speech`, provider `elevenlabs`) + config key `elevenlabs_api_key`.
3. Voice clone helper: `gengoya voice clone <name> <files...>` → `POST /v1/voices/add` → prints `voice_id`.
4. Tests with recorded fixtures (no live calls in CI), SPEC new section, skill.md update.
5. strichka: per-language yaml selects provider + voice (`voice.provider: elevenlabs`,
   `voice.voice: <voice_id>`, `voice.lang`). Today strichka only knows Gemini voices.

## Then (film)
- Translate the EN script to PL / UA / RU / ES; render each with the cloned voice.
- Recut with strichka, director (imn-director) reviews, bureau swaps
  `imn-ai-bureau/site/public/film/*` per language and deploys.
- Scene sources: `imn-ai-bureau/design/film/` (`?lang=`), capture: `imn-ai-bureau/film/capture.mjs`.
