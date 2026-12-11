package cmd

import (
	"bytes"
	"context"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iamnikolie/gengoya/internal/config"
	"github.com/iamnikolie/gengoya/internal/jobs"
	"github.com/iamnikolie/gengoya/internal/lipsync"
	"github.com/iamnikolie/gengoya/internal/provider"
	"github.com/iamnikolie/gengoya/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLipsyncDuration(t *testing.T) {
	m := videoModelFor(t, "happywan")
	cases := []struct {
		secs float64
		want int
	}{
		{2.0, 2}, {2.01, 3}, {3.58, 4}, {4.0, 4}, {4.0000001, 4}, {4.2, 5}, {44.2, 45}, {45.0, 45},
	}
	for _, c := range cases {
		got, err := lipsyncDuration(m, c.secs)
		require.NoError(t, err, c.secs)
		assert.Equal(t, c.want, got, "%v s", c.secs)
	}
	_, err := lipsyncDuration(m, 1.99)
	assert.ErrorContains(t, err, "at least 2 s")
	_, err = lipsyncDuration(m, 0.3)
	assert.ErrorContains(t, err, "at least 2 s")
	_, err = lipsyncDuration(m, 45.4)
	assert.ErrorContains(t, err, "at most 45 s")
	_, err = lipsyncDuration(registry.Model{APIID: "x"}, 3)
	assert.ErrorContains(t, err, "no durations")
}

func TestBuildLipsyncPrompt(t *testing.T) {
	assert.Equal(t, lipsyncPromptTemplate, buildLipsyncPrompt(""))
	assert.Equal(t, lipsyncPromptTemplate, buildLipsyncPrompt("   \n"))
	got := buildLipsyncPrompt(" Only the bulldog on the left speaks. ")
	assert.True(t, strings.HasPrefix(got, "Image 1 shows the character. The character speaks the line from Audio 1,"))
	assert.Contains(t, got, "Use Audio 1 as the dialogue track, unchanged. Static camera.")
	assert.True(t, strings.HasSuffix(got, " Only the bulldog on the left speaks."))

	assert.Equal(t, "only the bulldog speaks", lipsyncJobPrompt(" only the bulldog speaks ", "/x/03.wav"))
	assert.Equal(t, "lipsync 03-persyk", lipsyncJobPrompt("", "/x/y/03-persyk.wav"))
}

func TestAudioSecondsWAV(t *testing.T) {
	// 3.58 s of 24 kHz mono 16-bit, the live-proven input length.
	pcm := make([]byte, int(3.58*24000)*2)
	wav := provider.WrapPCMAsWAV(pcm, 24000, 1, 16)
	secs, err := audioSeconds(context.Background(), "line.wav", wav)
	require.NoError(t, err)
	assert.InDelta(t, 3.58, secs, 0.001)
	m := videoModelFor(t, "happywan")
	d, err := lipsyncDuration(m, secs)
	require.NoError(t, err)
	assert.Equal(t, 4, d)

	// Not a WAV and not probe-able: a clear error, no panic.
	_, err = audioSeconds(context.Background(), filepath.Join(t.TempDir(), "missing.mp3"), []byte("not audio"))
	assert.ErrorContains(t, err, "cannot read the length")
}

func TestResolveLipsyncModelProvider(t *testing.T) {
	reg := testReg(t)

	sel, err := resolveLipsyncModelProvider(reg, "", "")
	require.NoError(t, err)
	assert.Equal(t, "happywan", sel.Alias)
	assert.Equal(t, "runway", sel.Provider)

	sel, err = resolveLipsyncModelProvider(reg, "happywan-prime", "")
	require.NoError(t, err)
	assert.Equal(t, "happywan-prime", sel.Alias)
	sel, err = resolveLipsyncModelProvider(reg, "", "runway")
	require.NoError(t, err)
	assert.Equal(t, "happywan", sel.Alias)

	for _, bad := range []string{"seedance-2.5", "veo-3.1", "omni-flash", "nano-banana-3"} {
		_, err = resolveLipsyncModelProvider(reg, bad, "")
		assert.ErrorContains(t, err, "cannot lip-sync", bad)
	}
	_, err = resolveLipsyncModelProvider(reg, "no-such", "")
	assert.ErrorContains(t, err, "unknown model alias")
	_, err = resolveLipsyncModelProvider(reg, "happywan", "gemini")
	assert.ErrorContains(t, err, "belongs to provider")
	_, err = resolveLipsyncModelProvider(reg, "", "gemini")
	assert.ErrorContains(t, err, "no lip-sync model")
}

func TestLipsyncResolveParamsAndRatio(t *testing.T) {
	m := videoModelFor(t, "happywan")
	// Defaults the command applies: 720p, 9:16.
	res, dur, asp, err := resolveVideoParams(m, "", "4", lipsyncDefaultAspect, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"720p", "4", "9:16"}, []string{res, dur, asp})
	ratio, _, err := registry.VideoRatio(m, res, asp, false)
	require.NoError(t, err)
	assert.Equal(t, "720:1280", ratio)

	res, _, asp, err = resolveVideoParams(m, "480p", "4", "9:16", 1)
	require.NoError(t, err)
	ratio, _, _ = registry.VideoRatio(m, res, asp, false)
	assert.Equal(t, "480:854", ratio)

	_, _, _, err = resolveVideoParams(m, "4k", "4", "9:16", 1)
	assert.Error(t, err)
	_, _, _, err = resolveVideoParams(m, "", "46", "9:16", 1)
	assert.Error(t, err)

	// 4 s at 720p = $0.40 (the live-run estimate); under the $1 guard. 45 s of 1080p prime trips it.
	assert.InDelta(t, 0.40, registry.EstimateVideoCost(m, "720p", "4"), 1e-9)
	prime := videoModelFor(t, "happywan-prime")
	assert.Greater(t, registry.EstimateVideoCost(prime, "1080p", "45"), videoCostThreshold)
}

// A lip-sync request carries the audio as a reference and is checked by the
// shared pre-call path.
func TestLipsyncRequestChecked(t *testing.T) {
	m := videoModelFor(t, "happywan")
	req := provider.VideoRequest{
		Model: m, Prompt: buildLipsyncPrompt(""), Resolution: "720p", Aspect: "9:16", Duration: "4",
		RefImages: [][]byte{[]byte("\x89PNG\r\n\x1a\nx")}, RefImageNames: []string{"f.png"},
		RefAudio: [][]byte{[]byte("RIFFxxxx")}, RefAudioNames: []string{"l.wav"},
	}
	require.NoError(t, provider.CheckVideoRequest(req))

	req.RefAudioNames = []string{"l.ogg"}
	assert.ErrorContains(t, provider.CheckVideoRequest(req), "unsupported audio file")
	req.RefAudioNames = []string{"l.wav"}
	req.Model = videoModelFor(t, "kling-4")
	assert.Error(t, provider.CheckVideoRequest(req))
}

func TestVideoMetaCarriesLipsyncAudio(t *testing.T) {
	off := 300
	job := jobs.Job{Model: "happywan", CostEstimateUSD: 0.4, CostUSD: 0.2, CostSource: provider.CostSourceUsage, Audio: "original", AudioOffsetMS: &off}
	m := videoMetaFor(job, jobs.StateFetched, 0)
	assert.Equal(t, "original", m.Audio)
	require.NotNil(t, m.AudioOffsetMS)
	assert.Equal(t, 300, *m.AudioOffsetMS)
	assert.InDelta(t, 0.20, m.CostEstimateUSD, 1e-9, "real cost.credits/100 wins over the estimate")

	var errBuf, outBuf bytes.Buffer
	require.NoError(t, emitVideoResult([]videoArtifact{{Path: "/o/03.mp4", Poster: "/o/03-poster.png"}}, m, false, &outBuf, &errBuf))
	assert.Equal(t, "/o/03.mp4\n/o/03-poster.png\n", outBuf.String(), "stdout contract is the same as video")
	assert.Contains(t, errBuf.String(), "audio=original offset=300ms")
	assert.Contains(t, errBuf.String(), "cost≈$0.20")

	// A plain video clip's status line is unchanged.
	errBuf.Reset()
	require.NoError(t, emitVideoResult([]videoArtifact{{Path: "/o/a.mp4"}}, videoMetaFor(jobs.Job{Model: "omni-flash"}, jobs.StateFetched, 0), false, &outBuf, &errBuf))
	assert.NotContains(t, errBuf.String(), "audio=")

	errBuf.Reset()
	m.Audio, m.AudioOffsetMS = "model", nil
	require.NoError(t, emitVideoResult([]videoArtifact{{Path: "/o/a.mp4"}}, m, false, &outBuf, &errBuf))
	assert.Contains(t, errBuf.String(), "audio=model")
	assert.NotContains(t, errBuf.String(), "offset=")
}

func TestJobRecordKeepAudioRoundTrip(t *testing.T) {
	dir := t.TempDir()
	off := -40
	j := jobs.Job{ID: "abc", Operation: "runway/tasks/abc", KeepAudioFrom: "/a/line.wav", Audio: "original", AudioOffsetMS: &off}
	require.NoError(t, jobs.Save(dir, j))
	got, err := jobs.Load(dir, "abc")
	require.NoError(t, err)
	assert.Equal(t, "/a/line.wav", got.KeepAudioFrom, "a detached job remembers the file for jobs fetch")
	require.NotNil(t, got.AudioOffsetMS)
	assert.Equal(t, -40, *got.AudioOffsetMS)

	// A zero offset survives (pointer, not omitempty-zero).
	zero := 0
	j.ID, j.AudioOffsetMS = "zero", &zero
	require.NoError(t, jobs.Save(dir, j))
	got, err = jobs.Load(dir, "zero")
	require.NoError(t, err)
	require.NotNil(t, got.AudioOffsetMS)
	assert.Equal(t, 0, *got.AudioOffsetMS)
}

// ---- keep-audio end to end with the real ffmpeg (skipped without it) ----

func needFFmpeg(t *testing.T) string {
	t.Helper()
	bin := ffmpegPath()
	if bin == "" {
		t.Skip("ffmpeg not on PATH")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not on PATH")
	}
	return bin
}

// words is a speech-like mono signal at rate: noise bursts of varying length
// and loudness with gaps between them.
func words(seed int64, seconds float64, rate int) []byte {
	rng := rand.New(rand.NewSource(seed))
	n := int(seconds * float64(rate))
	pcm := make([]byte, 2*n)
	put := func(i int, v int16) { pcm[2*i], pcm[2*i+1] = byte(uint16(v)), byte(uint16(v)>>8) }
	for i := 0; i < n; {
		i += int((0.08 + rng.Float64()*0.25) * float64(rate))
		w := int((0.10 + rng.Float64()*0.35) * float64(rate))
		amp := 3000 + rng.Float64()*9000
		for j := 0; j < w && i < n; j, i = j+1, i+1 {
			put(i, int16(amp*(0.5+0.5*math.Sin(math.Pi*float64(j)/float64(w)))*(rng.Float64()*2-1)))
		}
	}
	return pcm
}

func ffprobeStreams(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,codec_name", "-of", "csv=p=0", path).Output()
	require.NoError(t, err)
	return string(out)
}

func TestMergeOriginalAudioRealFFmpeg(t *testing.T) {
	bin := needFFmpeg(t)
	dir := t.TempDir()

	// The "original line" (24 kHz mono, 4 s) and a model clip: black video with
	// the line re-voiced (quieter, noisy, AAC) and starting 300 ms late.
	orig := filepath.Join(dir, "line.wav")
	require.NoError(t, os.WriteFile(orig, provider.WrapPCMAsWAV(words(7, 4, 24000), 24000, 1, 16), 0o644))
	clipPath := filepath.Join(dir, "model.mp4")
	out, err := exec.Command(bin, "-nostdin", "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:r=10:d=4.3",
		"-i", orig,
		"-filter_complex", "[1:a]volume=0.5,adelay=300:all=1,apad[a]",
		"-map", "0:v", "-map", "[a]", "-t", "4.3", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", clipPath).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg cannot synthesize the clip: %v: %s", err, out)
	}
	clip, err := os.ReadFile(clipPath)
	require.NoError(t, err)

	var note bytes.Buffer
	old := stderr
	stderr = &note
	t.Cleanup(func() { stderr = old })

	merged, offset, err := mergeOriginalAudio(context.Background(), clip, orig, "4")
	require.NoError(t, err)
	assert.InDelta(t, 300, offset, 20, "the model's track is 300 ms late: %s", note.String())
	assert.Contains(t, note.String(), "keep-audio: model track is +")

	mergedPath := filepath.Join(dir, "merged.mp4")
	require.NoError(t, os.WriteFile(mergedPath, merged, 0o644))
	streams := ffprobeStreams(t, mergedPath)
	assert.Contains(t, streams, "video")
	assert.Contains(t, streams, "h264", "video stream is copied, not re-encoded")
	assert.Contains(t, streams, "aac")
	assert.InDelta(t, 4.3, probeDuration(context.Background(), mergedPath), 0.15, "cut to the clip length")

	// The result carries the original line at the model's offset: aligning its
	// audio against the model's own track now finds ~0.
	mergedPCM, err := decodeMono(context.Background(), bin, mergedPath)
	require.NoError(t, err)
	clipPCM, err := decodeMono(context.Background(), bin, clipPath)
	require.NoError(t, err)
	al := lipsync.Align(mergedPCM, clipPCM, lipsync.Rate)
	assert.True(t, al.Confident)
	assert.InDelta(t, 0, al.OffsetMS, 20)
	assert.Greater(t, al.Corr, 0.8)
}

func TestRestoreAudioFallsBackToModelAudio(t *testing.T) {
	var note bytes.Buffer
	old := stderr
	stderr = &note
	t.Cleanup(func() { stderr = old })

	clip := []byte("model clip bytes")
	job := jobs.Job{KeepAudioFrom: filepath.Join(t.TempDir(), "gone.wav"), Duration: "4"}
	got := restoreAudio(context.Background(), &job, []provider.Video{{Data: clip, MimeType: "video/mp4"}})
	require.Len(t, got, 1)
	assert.Equal(t, clip, got[0].Data, "a failed merge never loses the paid clip")
	assert.Equal(t, "model", job.Audio)
	assert.Nil(t, job.AudioOffsetMS)
	assert.Contains(t, note.String(), "--keep-audio failed")
	assert.Contains(t, note.String(), "the clip keeps the model's audio")
}

func TestMergeOriginalAudioWeakAlignmentUsesZero(t *testing.T) {
	bin := needFFmpeg(t)
	dir := t.TempDir()
	orig := filepath.Join(dir, "line.wav")
	require.NoError(t, os.WriteFile(orig, provider.WrapPCMAsWAV(words(1, 4, 24000), 24000, 1, 16), 0o644))
	other := filepath.Join(dir, "other.wav")
	require.NoError(t, os.WriteFile(other, provider.WrapPCMAsWAV(words(2, 4, 24000), 24000, 1, 16), 0o644))
	clipPath := filepath.Join(dir, "model.mp4")
	if out, err := exec.Command(bin, "-nostdin", "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:r=10:d=4",
		"-i", other, "-map", "0:v", "-map", "1:a", "-t", "4", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", clipPath).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot synthesize the clip: %v: %s", err, out)
	}
	clip, err := os.ReadFile(clipPath)
	require.NoError(t, err)

	var note bytes.Buffer
	old := stderr
	stderr = &note
	t.Cleanup(func() { stderr = old })

	_, offset, err := mergeOriginalAudio(context.Background(), clip, orig, "4")
	require.NoError(t, err)
	assert.Zero(t, offset)
	assert.Contains(t, note.String(), "alignment is weak")
	assert.Contains(t, note.String(), "using offset 0")
}

// The config and key plumbing for a lip-sync job is the Runway one.
func TestLipsyncJobRoutesToRunway(t *testing.T) {
	oldCfg, oldClient, oldProfile := cfg, httpClient, profile
	t.Cleanup(func() { cfg, httpClient, profile = oldCfg, oldClient, oldProfile })
	httpClient, profile = nil, "t"
	cfg = &config.Config{Providers: map[string]config.ProviderKeys{"runway": {APIKey: "key_" + strconv.Itoa(1234567890)}}}
	vp, err := videoProviderFor("runway")
	require.NoError(t, err)
	_, ok := vp.(*provider.Runway)
	assert.True(t, ok)
}
