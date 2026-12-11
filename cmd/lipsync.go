package cmd

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/gengoya/internal/jobs"
	"github.com/iamnikolie/gengoya/internal/lipsync"
	"github.com/iamnikolie/gengoya/internal/provider"
	"github.com/iamnikolie/gengoya/internal/registry"
	"github.com/spf13/cobra"
)

// lipsyncPromptTemplate refers to the inputs the way HappyWan numbers them
// (Image 1, Audio 1); the user's --prompt is appended to it.
const lipsyncPromptTemplate = "Image 1 shows the character. The character speaks the line from Audio 1, mouth moving in exact lip sync with Audio 1. Use Audio 1 as the dialogue track, unchanged. Static camera."

// lipsyncDefaultAspect is the default --aspect: lip-sync clips are mostly
// vertical character shots.
const lipsyncDefaultAspect = "9:16"

var (
	lipsyncImage      string
	lipsyncAudio      string
	lipsyncPrompt     string
	lipsyncResolution string
	lipsyncKeepAudio  bool
)

var lipsyncCmd = &cobra.Command{
	Use:   "lipsync",
	Short: "Make a character in a still image speak an audio line (lip-sync video)",
	Long: `Generate a clip in which the character in --image speaks --audio, with the mouth
moving in sync (Runway HappyWan, reference mode). The clip length follows the audio
(rounded up to whole seconds, 2-45 s). Works on non-human faces too.

The model re-voices the line: the audio inside the clip is its rendering of the
text, not your file. --keep-audio puts your original audio back (ffmpeg), aligned to
the mouth movement by the best offset of the two energy envelopes.

Output is the same as 'gengoya video': the clip path, then its poster path.`,
	Args:        cobra.NoArgs,
	Annotations: map[string]string{"kind": "lipsync"},
	RunE: func(cmd *cobra.Command, args []string) error {
		if lipsyncImage == "" || lipsyncAudio == "" {
			return fmt.Errorf("--image and --audio are required")
		}
		if nImages != 1 {
			return fmt.Errorf("lipsync returns one clip per request; -n must be 1")
		}
		m := sel.Model
		if !m.AudioRef {
			return fmt.Errorf("model %q cannot lip-sync (no audio reference); use happywan or happywan-prime", sel.Alias)
		}
		if lipsyncKeepAudio && ffmpegPath() == "" {
			return fmt.Errorf("--keep-audio needs ffmpeg on PATH")
		}

		img, err := os.ReadFile(lipsyncImage)
		if err != nil {
			return fmt.Errorf("read --image %s: %w", lipsyncImage, err)
		}
		switch ct := http.DetectContentType(img); ct {
		case "image/jpeg", "image/png", "image/webp":
		default:
			return fmt.Errorf("--image %s is %s, not a JPEG, PNG or WebP image", lipsyncImage, ct)
		}
		aud, err := os.ReadFile(lipsyncAudio)
		if err != nil {
			return fmt.Errorf("read --audio %s: %w", lipsyncAudio, err)
		}
		if provider.RunwayAudioMime(lipsyncAudio) == "" {
			return fmt.Errorf("--audio %s: unsupported type; use wav, mp3, m4a, flac or aac", lipsyncAudio)
		}

		secs, err := audioSeconds(cmd.Context(), lipsyncAudio, aud)
		if err != nil {
			return err
		}
		dur, err := lipsyncDuration(m, secs)
		if err != nil {
			return err
		}
		asp := aspectFlag
		if asp == "" {
			asp = lipsyncDefaultAspect
		}
		res, durS, aspect, err := resolveVideoParams(m, lipsyncResolution, strconv.Itoa(dur), asp, 1)
		if err != nil {
			return err
		}

		req := provider.VideoRequest{
			Model:         m,
			Prompt:        buildLipsyncPrompt(lipsyncPrompt),
			Resolution:    res,
			Aspect:        aspect,
			Duration:      durS,
			RefImages:     [][]byte{img},
			RefImageNames: []string{lipsyncImage},
			RefAudio:      [][]byte{aud},
			RefAudioNames: []string{lipsyncAudio},
			Detach:        videoDetach,
		}
		// Refuse bad combinations before the cost prompt, like `video`.
		if err := provider.CheckVideoRequest(req); err != nil {
			return err
		}

		tmpl := jobs.Job{
			Provider:     sel.Provider,
			Model:        sel.Alias,
			APIID:        m.APIID,
			Prompt:       lipsyncJobPrompt(lipsyncPrompt, lipsyncAudio),
			Resolution:   res,
			Duration:     durS,
			Aspect:       aspect,
			OutDir:       outDir,
			Name:         nameBase,
			PosterFrames: posterFrames,
			Audio:        "model", // until --keep-audio replaces it at fetch time
		}
		if lipsyncKeepAudio {
			abs, err := filepath.Abs(lipsyncAudio)
			if err != nil {
				return fmt.Errorf("--audio %s: %w", lipsyncAudio, err)
			}
			tmpl.KeepAudioFrom, tmpl.Audio = abs, ""
		}
		return submitVideo(cmd, req, tmpl, registry.EstimateVideoCost(m, res, durS))
	},
}

// buildLipsyncPrompt appends the user's scene/character text to the template.
func buildLipsyncPrompt(user string) string {
	user = strings.TrimSpace(user)
	if user == "" {
		return lipsyncPromptTemplate
	}
	return lipsyncPromptTemplate + " " + user
}

// lipsyncJobPrompt is the human label of a job (list, filenames): the user's
// prompt, else the audio file's name.
func lipsyncJobPrompt(user, audioPath string) string {
	if u := strings.TrimSpace(user); u != "" {
		return u
	}
	base := filepath.Base(audioPath)
	return "lipsync " + strings.TrimSuffix(base, filepath.Ext(base))
}

// lipsyncDuration is ceil(audio seconds) clamped to the model's range; audio
// outside the range is an error (Runway takes reference audio of 2-45 s).
func lipsyncDuration(m registry.Model, secs float64) (int, error) {
	lo, hi, ok := registry.DurationRange(m)
	if !ok {
		return 0, fmt.Errorf("model %q declares no durations", m.APIID)
	}
	if secs < float64(lo) {
		return 0, fmt.Errorf("audio is %.2f s; %s needs at least %d s of audio", secs, m.APIID, lo)
	}
	d := int(math.Ceil(secs - 1e-6)) // a header that rounds to 4.0000001 s is 4 s
	if d > hi {
		return 0, fmt.Errorf("audio is %.2f s; %s takes at most %d s", secs, m.APIID, hi)
	}
	if d < lo {
		d = lo
	}
	return d, nil
}

// audioSeconds returns the playback length of an audio file: read from the
// header for a PCM WAV, otherwise via ffprobe.
func audioSeconds(ctx context.Context, path string, data []byte) (float64, error) {
	if s := provider.WAVSeconds(data); s > 0 {
		return s, nil
	}
	if s := probeDuration(ctx, path); s > 0 {
		return s, nil
	}
	return 0, fmt.Errorf("cannot read the length of %s: use a PCM .wav, or install ffmpeg (ffprobe) for other formats", path)
}

// restoreAudio puts the original audio back into every downloaded clip
// (--keep-audio). The clip is the paid deliverable, so a failure here is a note
// on stderr and the clip keeps the model's audio — it never loses the clip.
func restoreAudio(ctx context.Context, job *jobs.Job, videos []provider.Video) []provider.Video {
	job.Audio, job.AudioOffsetMS = "model", nil
	for i, v := range videos {
		out, off, err := mergeOriginalAudio(ctx, v.Data, job.KeepAudioFrom, job.Duration)
		if err != nil {
			fmt.Fprintf(stderr, "note: --keep-audio failed (%v); the clip keeps the model's audio\n", err)
			continue
		}
		videos[i].Data = out
		videos[i].MimeType = "video/mp4"
		job.Audio, job.AudioOffsetMS = "original", &off
	}
	return videos
}

// mergeOriginalAudio decodes the clip's own track and the original file, finds
// where the model's track sits against the original, and re-muxes the clip with
// the original audio placed at that offset (video stream copied). It returns the
// new mp4 bytes and the offset used in ms; a poor alignment uses offset 0.
func mergeOriginalAudio(ctx context.Context, clip []byte, audioPath, fallbackDuration string) ([]byte, int, error) {
	ffmpeg := ffmpegPath()
	if ffmpeg == "" {
		return nil, 0, fmt.Errorf("ffmpeg not found on PATH")
	}
	if _, err := os.Stat(audioPath); err != nil {
		return nil, 0, fmt.Errorf("original audio is gone: %w", err)
	}
	tmp, err := os.MkdirTemp("", "gengoya-keepaudio-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(tmp)
	clipPath, outPath := filepath.Join(tmp, "clip.mp4"), filepath.Join(tmp, "out.mp4")
	if err := os.WriteFile(clipPath, clip, 0o600); err != nil {
		return nil, 0, err
	}

	clipPCM, err := decodeMono(ctx, ffmpeg, clipPath)
	if err != nil {
		return nil, 0, fmt.Errorf("decode clip audio: %w", err)
	}
	origPCM, err := decodeMono(ctx, ffmpeg, audioPath)
	if err != nil {
		return nil, 0, fmt.Errorf("decode original audio: %w", err)
	}

	al := lipsync.Align(clipPCM, origPCM, lipsync.Rate)
	offset := al.OffsetMS
	if al.Confident {
		fmt.Fprintf(stderr, "keep-audio: model track is %+d ms against the original (envelope corr %.2f, median %.2f); placing the original at that offset\n", offset, al.Corr, al.Median)
	} else {
		fmt.Fprintf(stderr, "keep-audio: alignment is weak (best %+d ms, corr %.2f, median %.2f); using offset 0\n", al.BestMS, al.Corr, al.Median)
	}

	secs := probeDuration(ctx, clipPath)
	if secs <= 0 {
		secs, _ = strconv.ParseFloat(fallbackDuration, 64)
	}
	if out, err := exec.CommandContext(ctx, ffmpeg, lipsync.KeepAudioArgs(clipPath, audioPath, outPath, offset, secs)...).CombinedOutput(); err != nil {
		return nil, 0, fmt.Errorf("ffmpeg mux: %w: %s", err, strings.TrimSpace(string(out)))
	}
	merged, err := os.ReadFile(outPath)
	if err != nil {
		return nil, 0, err
	}
	return merged, offset, nil
}

// decodeMono decodes any audio/video file to mono s16le samples via ffmpeg.
func decodeMono(ctx context.Context, ffmpeg, path string) ([]int16, error) {
	var stdout, stderrBuf bytes.Buffer
	c := exec.CommandContext(ctx, ffmpeg, lipsync.DecodeArgs(path)...)
	c.Stdout, c.Stderr = &stdout, &stderrBuf
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderrBuf.String()))
	}
	return lipsync.ParsePCM16LE(stdout.Bytes()), nil
}

func init() {
	f := lipsyncCmd.Flags()
	f.StringVar(&lipsyncImage, "image", "", "image of the character (JPEG, PNG or WebP)")
	f.StringVar(&lipsyncAudio, "audio", "", "line to speak: wav, mp3, m4a, flac or aac, 2-45 s")
	f.StringVar(&lipsyncPrompt, "prompt", "", "extra scene/character text appended to the built-in prompt (e.g. which character speaks)")
	f.StringVar(&lipsyncResolution, "resolution", "", "480p|720p|1080p (default 720p)")
	f.BoolVar(&lipsyncKeepAudio, "keep-audio", false, "replace the clip's audio (the model's re-voicing) with the original file, aligned by energy envelope (needs ffmpeg)")
	f.BoolVar(&videoDetach, "detach", false, "start the job, print the operation name, and exit (jobs fetch applies --keep-audio)")
	f.DurationVar(&videoPollInterval, "poll-interval", 10*time.Second, "operation poll interval")
	f.DurationVar(&videoTimeout, "timeout", 15*time.Minute, "give up waiting after this long (0 = no limit)")
	f.IntVar(&posterFrames, "poster-frames", 4, "PNG contact-sheet frames written next to the clip (0 = off)")
	rootCmd.AddCommand(lipsyncCmd)
}
