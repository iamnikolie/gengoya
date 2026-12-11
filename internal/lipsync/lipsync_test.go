package lipsync

import (
	"encoding/binary"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// speechLike builds a mono signal of noise bursts ("words") of varying loudness
// separated by silence, seconds long at Rate.
func speechLike(seed int64, seconds float64) []int16 {
	rng := rand.New(rand.NewSource(seed))
	out := make([]int16, int(seconds*Rate))
	for i := 0; i < len(out); {
		gap := int((0.08 + rng.Float64()*0.25) * Rate)
		word := int((0.10 + rng.Float64()*0.35) * Rate)
		amp := 2000 + rng.Float64()*9000
		i += gap
		for j := 0; j < word && i < len(out); j, i = j+1, i+1 {
			// a slow swell inside the word, like syllable stress
			env := 0.5 + 0.5*math.Sin(math.Pi*float64(j)/float64(word))
			out[i] = int16(amp * env * (rng.Float64()*2 - 1))
		}
	}
	return out
}

// lead puts ms of silence before sig, like a line recorded with room to breathe.
func lead(sig []int16, ms int) []int16 {
	return append(make([]int16, ms*Rate/1000), sig...)
}

func delay(sig []int16, ms int) []int16 {
	n := ms * Rate / 1000
	if n >= 0 {
		return append(make([]int16, n), sig...)
	}
	return sig[-n:]
}

// reVoice mimics the model's rendering: different loudness, a noise floor.
func reVoice(sig []int16, seed int64) []int16 {
	rng := rand.New(rand.NewSource(seed))
	out := make([]int16, len(sig))
	for i, v := range sig {
		out[i] = int16(float64(v)*0.6 + (rng.Float64()*2-1)*150)
	}
	return out
}

func TestAlignFindsKnownOffset(t *testing.T) {
	orig := lead(speechLike(1, 6), 700)
	for _, ms := range []int{0, 300, 120, 580, -250, -590} {
		clip := reVoice(delay(orig, ms), 99)
		a := Align(clip, orig, Rate)
		assert.True(t, a.Confident, "offset %d: corr %.2f median %.2f", ms, a.Corr, a.Median)
		assert.Equal(t, ms, a.OffsetMS, "offset %d", ms)
		assert.Equal(t, ms, a.BestMS)
		assert.Greater(t, a.Corr, 0.8)
	}
}

func TestAlignSurvivesDifferentLength(t *testing.T) {
	orig := lead(speechLike(2, 5), 700)
	// the model's clip is longer than the line (a quiet tail) and starts late
	clip := reVoice(append(delay(orig, 300), make([]int16, 2*Rate)...), 7)
	a := Align(clip, orig, Rate)
	assert.True(t, a.Confident)
	assert.Equal(t, 300, a.OffsetMS)
}

func TestAlignRejectsUnrelatedAudio(t *testing.T) {
	// Correlation alone is chance-level on a few seconds of speech (these two
	// reach ~0.4), so an unrelated pair must be refused on the speech edges.
	a := Align(lead(speechLike(3, 5), 700), lead(speechLike(4, 5), 700), Rate)
	assert.False(t, a.Confident, "unrelated tracks must not be trusted: corr %.2f onset %d end %d best %d", a.Corr, a.OnsetMS, a.EndMS, a.BestMS)
	assert.Zero(t, a.OffsetMS, "no confidence means no offset applied")
}

func TestAlignEdgeCases(t *testing.T) {
	assert.Equal(t, Alignment{}, Align(nil, nil, Rate))
	assert.Equal(t, Alignment{}, Align(make([]int16, 10), speechLike(1, 3), Rate))
	// silence has no envelope variance → nothing to align
	a := Align(make([]int16, 4*Rate), make([]int16, 4*Rate), Rate)
	assert.False(t, a.Confident)
}

func TestEnvelope(t *testing.T) {
	assert.Nil(t, Envelope(make([]int16, 100), Rate), "shorter than one window")
	env := Envelope(make([]int16, Rate), Rate) // 1 s of silence
	require.NotEmpty(t, env)
	assert.Len(t, env, (Rate-160)/80+1)
	for _, v := range env {
		assert.Zero(t, v)
	}
	loud := make([]int16, Rate)
	for i := range loud {
		loud[i] = 8000
	}
	assert.InDelta(t, math.Log1p(8000), Envelope(loud, Rate)[0], 1e-9)
}

func TestParsePCM16LE(t *testing.T) {
	b := make([]byte, 6)
	binary.LittleEndian.PutUint16(b[0:], 1)
	binary.LittleEndian.PutUint16(b[2:], 0xFFFF) // -1
	binary.LittleEndian.PutUint16(b[4:], 0x8000) // -32768
	assert.Equal(t, []int16{1, -1, -32768}, ParsePCM16LE(b))
	assert.Equal(t, []int16{1}, ParsePCM16LE([]byte{1, 0, 9}), "odd trailing byte is dropped")
}

func TestDecodeArgs(t *testing.T) {
	assert.Equal(t, []string{"-nostdin", "-v", "error", "-i", "/a/b.wav", "-vn", "-ac", "1", "-ar", "8000", "-f", "s16le", "-"}, DecodeArgs("/a/b.wav"))
}

func TestKeepAudioArgs(t *testing.T) {
	got := KeepAudioArgs("/t/clip.mp4", "/a/line.wav", "/t/out.mp4", 300, 4.04)
	assert.Equal(t, []string{
		"-nostdin", "-y", "-loglevel", "error",
		"-i", "/t/clip.mp4", "-i", "/a/line.wav",
		"-map", "0:v:0", "-map", "1:a:0",
		"-c:v", "copy",
		"-af", "adelay=300:all=1,apad",
		"-c:a", "aac", "-b:a", "192k",
		"-t", "4.040",
		"-movflags", "+faststart",
		"/t/out.mp4",
	}, got)

	// video is copied, never re-encoded; audio is AAC
	joined := strings.Join(got, " ")
	assert.Contains(t, joined, "-c:v copy")
	assert.Contains(t, joined, "-c:a aac")

	assert.Contains(t, KeepAudioArgs("c", "a", "o", 0, 3), "apad", "zero offset: pad only")
	neg := KeepAudioArgs("c", "a", "o", -250, 3)
	assert.Contains(t, neg, "atrim=start=0.250,asetpts=PTS-STARTPTS,apad", "an early model track trims the original's head")
	assert.Contains(t, KeepAudioArgs("c", "a", "o", 0, 3), "3.000")
}

func TestAlignFalsePositiveRate(t *testing.T) {
	// Over many unrelated pairs only a few percent may pass the confidence test,
	// and re-voiced copies must nearly always be found at the right lag.
	fp, hit := 0, 0
	for i := int64(0); i < 200; i++ {
		if Align(speechLike(1000+i, 4), speechLike(5000+i, 4), Rate).Confident {
			fp++
		}
		o := speechLike(77+i, 4)
		ms := []int{300, 120, -250, 0, 500}[int(i)%5]
		if a := Align(reVoice(delay(o, ms), 5+i), o, Rate); a.Confident && a.OffsetMS == ms {
			hit++
		}
	}
	assert.LessOrEqual(t, fp, 14, "unrelated pairs passing: %d/200", fp)
	assert.GreaterOrEqual(t, hit, 170, "re-voiced copies found: %d/200", hit)
}

func TestSpeechEdges(t *testing.T) {
	// 1 s quiet, 1 s loud, 1 s quiet
	pcm := make([]int16, 3*Rate)
	for i := Rate; i < 2*Rate; i++ {
		pcm[i] = int16(6000 * math.Sin(float64(i)/7))
	}
	first, last, ok := SpeechEdges(Envelope(pcm, Rate))
	require.True(t, ok)
	assert.InDelta(t, 100, first, 3, "onset ~1.0 s")
	assert.InDelta(t, 200, last, 3, "end ~2.0 s")

	_, _, ok = SpeechEdges(Envelope(make([]int16, 3*Rate), Rate))
	assert.False(t, ok, "silence has no edges")
	_, _, ok = SpeechEdges(nil)
	assert.False(t, ok)
}

// A real clip may start with sound that is not the line (the model's own lead-in),
// so its speech onset disagrees with the lag. A strong correlation is trusted
// anyway (live: 0.76 at +610 ms while the onset said -10 ms).
func TestAlignStrongCorrelationBeatsBlurredOnset(t *testing.T) {
	orig := lead(speechLike(11, 4), 700)
	clip := reVoice(delay(orig, 600), 3)
	// loud noise where the model's track is otherwise quiet before the line
	for i := 0; i < 500*Rate/1000; i++ {
		clip[i] = int16(((i*7919)%2001 - 1000) * 6)
	}
	a := Align(clip, orig, Rate)
	assert.True(t, a.Confident, "corr %.2f onset %d end %d best %d", a.Corr, a.OnsetMS, a.EndMS, a.BestMS)
	assert.InDelta(t, 600, a.OffsetMS, 20)
}

func TestAlignRefusesPeakAtWindowEdge(t *testing.T) {
	orig := lead(speechLike(12, 4), 1500)
	clip := reVoice(delay(orig, MaxLagMS-10), 4) // the true lag sits on the edge of the search
	a := Align(clip, orig, Rate)
	assert.False(t, a.Confident, "a peak at the window edge may be cut off: best %d corr %.2f", a.BestMS, a.Corr)
	assert.Zero(t, a.OffsetMS)
}
