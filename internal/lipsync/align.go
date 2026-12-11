// Package lipsync holds the pure pieces behind `gengoya lipsync --keep-audio`:
// finding where the model's re-voiced track sits relative to the original line
// (energy-envelope cross-correlation) and building the ffmpeg arguments that put
// the original audio back into the clip. Nothing here touches the network or
// runs a process.
package lipsync

import (
	"encoding/binary"
	"math"
	"sort"
)

const (
	// Rate is the sample rate both tracks are decoded to before alignment.
	Rate = 8000
	// HopMS is the envelope step: the alignment resolution.
	HopMS = 10
	// windowMS is the RMS window around each envelope point.
	windowMS = 20
	// MaxLagMS is the search range either side of zero. Real HappyWan clips sit
	// +330..+610 ms behind the line (RESEARCH §16), so 600 would clip the peak.
	MaxLagMS = 1000

	// minCorr is the least envelope correlation a lag needs to be trusted when
	// the speech edges back it up. Two unrelated 4 s lines reach 0.3-0.5 by
	// chance, so correlation alone does not decide below strongCorr.
	minCorr = 0.30
	// strongCorr is trusted on its own: no unrelated synthetic pair reached it,
	// and the one live clip whose onset the model blurred scored 0.76.
	// Calibrated on synthetic speech-like bursts plus four real clips; re-check
	// against more model clips (RESEARCH §16) before loosening or tightening.
	strongCorr = 0.65
	// edgeGuardMS: a best lag this close to the search window's edge is a
	// truncated peak, never trusted.
	edgeGuardMS = 30
	// onsetTolMS and endTolMS are how far the speech-onset and speech-end
	// differences may sit from the correlation lag and still count as agreeing.
	onsetTolMS = 50
	endTolMS   = 80
	// minFrames is the smallest overlap that is worth correlating.
	minFrames = 50
)

// Alignment is the outcome of Align.
type Alignment struct {
	// OffsetMS is how far the model's track is delayed against the original:
	// clip(t) ≈ original(t - OffsetMS). Negative = the model's track runs early.
	// Zero when Confident is false.
	OffsetMS int
	// BestMS is the lag with the highest envelope correlation, trusted or not.
	BestMS int
	// Corr is the correlation at BestMS; Median the median over all lags.
	Corr, Median float64
	// OnsetMS and EndMS are how much later the model's track starts and stops
	// speaking than the original; HaveEdges is false when either track has no
	// clear speech edges.
	OnsetMS, EndMS int
	HaveEdges      bool
	// Confident reports whether BestMS is trusted: strongly correlated, or
	// correlated and agreeing with both speech edges.
	Confident bool
}

// ParsePCM16LE decodes little-endian signed 16-bit mono samples (ffmpeg -f s16le).
func ParsePCM16LE(b []byte) []int16 {
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return out
}

// Envelope returns the log RMS energy of pcm, one value per HopMS. Silence and
// speech differ by a few units, which makes the Pearson correlation in Align
// insensitive to the loudness difference between two renderings of one line.
func Envelope(pcm []int16, rate int) []float64 {
	hop := rate * HopMS / 1000
	win := rate * windowMS / 1000
	if hop < 1 || win < hop || len(pcm) < win {
		return nil
	}
	n := (len(pcm)-win)/hop + 1
	env := make([]float64, n)
	for i := range env {
		var sum float64
		for _, v := range pcm[i*hop : i*hop+win] {
			f := float64(v)
			sum += f * f
		}
		env[i] = math.Log1p(math.Sqrt(sum / float64(win)))
	}
	return env
}

// corrAt is the Pearson correlation of clip[i] against orig[i-lag] over the
// frames both cover. ok is false when the overlap is too short or flat.
func corrAt(clip, orig []float64, lag int) (float64, bool) {
	lo := 0
	if lag > 0 {
		lo = lag
	}
	hi := len(clip)
	if e := len(orig) + lag; e < hi {
		hi = e
	}
	n := hi - lo
	if n < minFrames {
		return 0, false
	}
	var ma, mb float64
	for i := lo; i < hi; i++ {
		ma += clip[i]
		mb += orig[i-lag]
	}
	ma /= float64(n)
	mb /= float64(n)
	var sab, saa, sbb float64
	for i := lo; i < hi; i++ {
		a, b := clip[i]-ma, orig[i-lag]-mb
		sab += a * b
		saa += a * a
		sbb += b * b
	}
	if saa == 0 || sbb == 0 {
		return 0, false
	}
	return sab / math.Sqrt(saa*sbb), true
}

// BestLag searches lags in [-maxLag, +maxLag] frames and returns the one with the
// highest correlation, that correlation, and the median over all searched lags.
// ok is false when no lag had enough overlap.
func BestLag(clip, orig []float64, maxLag int) (lag int, peak, median float64, ok bool) {
	var all []float64
	peak = math.Inf(-1)
	for l := -maxLag; l <= maxLag; l++ {
		c, valid := corrAt(clip, orig, l)
		if !valid {
			continue
		}
		all = append(all, c)
		if c > peak {
			peak, lag = c, l
		}
	}
	if len(all) == 0 {
		return 0, 0, 0, false
	}
	sort.Float64s(all)
	return lag, peak, all[len(all)/2], true
}

// edgeRun is how many consecutive frames must be speech for an edge to count.
const edgeRun = 4

// SpeechEdges returns the first and last speech frame of an envelope: frames
// above a threshold set a third of the way from the quiet floor (10th
// percentile) to the loud level (90th percentile), held for edgeRun frames. ok
// is false when the envelope has no usable contrast.
func SpeechEdges(env []float64) (first, last int, ok bool) {
	if len(env) < 2*edgeRun {
		return 0, 0, false
	}
	sorted := append([]float64(nil), env...)
	sort.Float64s(sorted)
	floor, top := sorted[len(sorted)/10], sorted[len(sorted)*9/10]
	if top-floor < 1 {
		return 0, 0, false
	}
	thr := floor + (top-floor)/3
	run := func(i int) bool {
		for k := 0; k < edgeRun; k++ {
			if env[i+k] < thr {
				return false
			}
		}
		return true
	}
	first, last = -1, -1
	for i := 0; i+edgeRun <= len(env); i++ {
		if run(i) {
			if first < 0 {
				first = i
			}
			last = i + edgeRun - 1
		}
	}
	if first < 0 {
		return 0, 0, false
	}
	return first, last, true
}

func absInt(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// Align finds the offset of the model's track (clip) against the original line,
// both mono s16le at rate. The envelope correlation proposes a lag; it is trusted
// (Confident, OffsetMS set) when the correlation is strong, or moderate and the
// lag agrees with where speech starts and ends in the two tracks — a second,
// independent cue, because a moderate correlation alone is chance-level on a few
// seconds of speech.
func Align(clip, orig []int16, rate int) Alignment {
	ce, oe := Envelope(clip, rate), Envelope(orig, rate)
	lag, peak, median, ok := BestLag(ce, oe, MaxLagMS/HopMS)
	if !ok {
		return Alignment{}
	}
	a := Alignment{BestMS: lag * HopMS, Corr: peak, Median: median}
	cf, cl, okc := SpeechEdges(ce)
	of, ol, oko := SpeechEdges(oe)
	if okc && oko {
		a.HaveEdges = true
		a.OnsetMS, a.EndMS = (cf-of)*HopMS, (cl-ol)*HopMS
	}
	inside := absInt(a.BestMS) <= MaxLagMS-edgeGuardMS
	edgesAgree := a.HaveEdges &&
		absInt(a.OnsetMS-a.BestMS) <= onsetTolMS &&
		absInt(a.EndMS-a.BestMS) <= endTolMS
	a.Confident = inside && (peak >= strongCorr || (peak >= minCorr && edgesAgree))
	if a.Confident {
		a.OffsetMS = a.BestMS
	}
	return a
}
