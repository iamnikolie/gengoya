package registry

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var runwayAliases = []string{"seedance-2.5", "seedance-2.5-flash", "kling-4", "kling-4-flash", "wan-3", "veo-3.1", "veo-3.1-fast", "happywan", "happywan-prime"}

func TestRunwayModelsAreConsistent(t *testing.T) {
	r := mustLoad(t)
	for _, alias := range runwayAliases {
		m, ok := r.Lookup(alias)
		require.True(t, ok, alias)
		assert.Equal(t, "runway", m.Provider, alias)
		assert.True(t, IsVideo(m), alias)
		assert.True(t, SupportsOp(m, "video"), alias)
		assert.Equal(t, "720p", DefaultResolution(m), "%s: 720p is the predictable default", alias)
		assert.NotEmpty(t, m.PriceNote, alias)

		for _, res := range m.Resolutions {
			assert.Greater(t, m.PricePerSec[res], 0.0, "%s %s needs a price", alias, res)
			require.Contains(t, m.Ratios, res, "%s %s needs a ratio table", alias, res)
			for _, asp := range m.AspectRatios {
				assert.NotEmpty(t, m.Ratios[res][asp], "%s %s %s needs a ratio", alias, res, asp)
			}
			if len(m.FrameRatios) > 0 {
				assert.NotEmpty(t, m.FrameRatios[res], "%s %s needs a frame ratio", alias, res)
			}
		}
		assert.Len(t, m.PricePerSec, len(m.Resolutions), alias)

		// Default duration: 5 where allowed, else the smallest allowed.
		if containsFold(m.Durations, "5") {
			assert.Equal(t, "5", DefaultDuration(m), alias)
		} else {
			assert.Equal(t, "4", DefaultDuration(m), alias)
		}
		assert.NoError(t, ValidateDuration(m, DefaultDuration(m)), alias)
	}
}

func TestRunwayDefaultAndGeminiDefaultUntouched(t *testing.T) {
	r := mustLoad(t)
	g, ok := r.DefaultVideoFor("gemini")
	require.True(t, ok)
	assert.Equal(t, "omni-flash", g)
	rw, ok := r.DefaultVideoFor("runway")
	require.True(t, ok)
	m, ok := r.Lookup(rw)
	require.True(t, ok)
	assert.Equal(t, "runway", m.Provider)
}

func TestRunwayPricesAndMinimums(t *testing.T) {
	cases := []struct {
		alias, res string
		perSec     float64
	}{
		{"seedance-2.5", "480p", 0.20}, {"seedance-2.5", "720p", 0.30}, {"seedance-2.5", "1080p", 0.68}, {"seedance-2.5", "4k", 1.10},
		{"seedance-2.5-flash", "480p", 0.13}, {"seedance-2.5-flash", "720p", 0.20},
		{"kling-4", "720p", 0.157}, {"kling-4", "1080p", 0.235},
		{"kling-4-flash", "720p", 0.094},
		{"wan-3", "480p", 0.05}, {"wan-3", "720p", 0.10}, {"wan-3", "1080p", 0.20},
		{"veo-3.1", "720p", 0.40}, {"veo-3.1", "1080p", 0.40},
		{"veo-3.1-fast", "720p", 0.15}, {"veo-3.1-fast", "1080p", 0.15},
	}
	r := mustLoad(t)
	for _, c := range cases {
		m, _ := r.Lookup(c.alias)
		assert.InDelta(t, c.perSec, VideoPricePerSec(m, c.res), 1e-9, "%s %s", c.alias, c.res)
	}

	seed, _ := r.Lookup("seedance-2.5")
	assert.InDelta(t, 0.80, seed.MinCost, 1e-9)
	assert.InDelta(t, 1.50, EstimateVideoCost(seed, "720p", "5"), 1e-9, "5 s x $0.30")
	assert.InDelta(t, 0.80, EstimateVideoCost(seed, "480p", "4"), 1e-9, "4 s x $0.20 = $0.80, exactly the minimum")
	flash, _ := r.Lookup("seedance-2.5-flash")
	assert.InDelta(t, 0.52, flash.MinCost, 1e-9)
	assert.InDelta(t, 0.52, EstimateVideoCost(flash, "480p", "4"), 1e-9)
	assert.InDelta(t, 1.00, EstimateVideoCost(flash, "720p", "5"), 1e-9)
	kf, _ := r.Lookup("kling-4-flash")
	assert.InDelta(t, 0.29, kf.MinCost, 1e-9)
	assert.InDelta(t, 0.29, EstimateVideoCost(kf, "720p", "3"), 1e-9, "3 s x $0.094 = $0.282 floors to $0.29")
	assert.InDelta(t, 0.47, EstimateVideoCost(kf, "720p", "5"), 1e-9, "docs: 47 credits for 5 s")

	// No minimum elsewhere, and a bad duration still prices as 0.
	veo, _ := r.Lookup("veo-3.1")
	assert.Zero(t, veo.MinCost)
	assert.InDelta(t, 3.20, EstimateVideoCost(veo, "720p", "8"), 1e-9)
	assert.Zero(t, EstimateVideoCost(seed, "720p", "abc"))
}

func TestRunwayDurationAllowLists(t *testing.T) {
	r := mustLoad(t)
	check := func(alias string, lo, hi int) {
		m, _ := r.Lookup(alias)
		for d := lo - 1; d <= hi+1; d++ {
			err := ValidateDuration(m, strconv.Itoa(d))
			if d < lo || d > hi {
				assert.Error(t, err, "%s %d", alias, d)
			} else {
				assert.NoError(t, err, "%s %d", alias, d)
			}
		}
	}
	check("kling-4", 3, 30)
	check("kling-4-flash", 3, 20)
	check("wan-3", 2, 30)
	check("seedance-2.5", 4, 30)
	check("seedance-2.5-flash", 4, 30)

	for _, a := range []string{"veo-3.1", "veo-3.1-fast"} {
		m, _ := r.Lookup(a)
		assert.Equal(t, []string{"4", "6", "8"}, m.Durations)
		assert.Error(t, ValidateDuration(m, "5"), "Veo has no 5 s")
	}
}

func TestVideoRatio(t *testing.T) {
	r := mustLoad(t)
	get := func(alias, res, aspect string, framed bool) (string, bool, error) {
		m, ok := r.Lookup(alias)
		require.True(t, ok, alias)
		return VideoRatio(m, res, aspect, framed)
	}

	ratio, follows, err := get("seedance-2.5", "720p", "16:9", false)
	require.NoError(t, err)
	assert.Equal(t, "1280:720", ratio)
	assert.False(t, follows)

	ratio, _, err = get("seedance-2.5", "4k", "9:16", false)
	require.NoError(t, err)
	assert.Equal(t, "2160:3840", ratio)

	ratio, _, err = get("seedance-2.5", "1080p", "21:9", true)
	require.NoError(t, err)
	assert.Equal(t, "2206:946", ratio, "Seedance has no frame_ratios: a first frame still sends the explicit size")

	ratio, _, err = get("veo-3.1", "1080p", "9:16", false)
	require.NoError(t, err)
	assert.Equal(t, "1080:1920", ratio)

	// Kling 4: explicit sizes for text_to_video, auto_* once a first frame is given.
	ratio, follows, err = get("kling-4", "1080p", "16:9", false)
	require.NoError(t, err)
	assert.Equal(t, "1920:1080", ratio)
	assert.False(t, follows)
	ratio, follows, err = get("kling-4", "1080p", "9:16", true)
	require.NoError(t, err)
	assert.Equal(t, "auto_1080p", ratio)
	assert.True(t, follows, "aspect follows the first frame")
	ratio, _, err = get("kling-4-flash", "720p", "1:1", true)
	require.NoError(t, err)
	assert.Equal(t, "auto_720p", ratio)

	// Wan: keyframes need auto_*, reference mode keeps explicit sizes.
	ratio, follows, err = get("wan-3", "480p", "16:9", true)
	require.NoError(t, err)
	assert.Equal(t, "auto_480p", ratio)
	assert.True(t, follows)
	ratio, follows, err = get("wan-3", "480p", "9:16", false)
	require.NoError(t, err)
	assert.Equal(t, "480:832", ratio)
	assert.False(t, follows)

	// Case-insensitive resolution; unknown pairs say what exists.
	ratio, _, err = get("wan-3", "720P", "4:3", false)
	require.NoError(t, err)
	assert.Equal(t, "1104:832", ratio)
	_, _, err = get("veo-3.1", "720p", "1:1", false)
	assert.ErrorContains(t, err, "available: 16:9, 9:16")
	_, _, err = get("veo-3.1", "4k", "16:9", false)
	assert.ErrorContains(t, err, "no ratio mapping for resolution")
	_, _, err = get("kling-4", "4k", "16:9", false)
	assert.Error(t, err, "Kling 4 4k is unpriced and not offered")
	m, _ := mustLoad(t).Lookup("kling-4")
	assert.Error(t, ValidateResolution(m, "4k"))
}

func TestRunwayCapabilityFields(t *testing.T) {
	r := mustLoad(t)
	m := func(a string) Model { x, _ := r.Lookup(a); return x }

	assert.Equal(t, []string{"first", "last"}, m("seedance-2.5").ImagePositions)
	assert.Equal(t, RefFieldPromptImage, m("seedance-2.5").RefField)
	assert.Equal(t, RefFieldPromptImage, m("wan-3").RefField)
	assert.Equal(t, RefFieldReferences, m("kling-4").RefField)
	assert.Equal(t, RefFieldReferences, m("kling-4-flash").RefField)
	assert.Empty(t, m("veo-3.1").RefField)
	assert.Zero(t, m("veo-3.1").MaxRefImages)
	assert.Empty(t, m("kling-4").ImagePositions, "Kling 4 documents no position shape: bare first-frame string")
	assert.Equal(t, []string{"first"}, m("kling-4-flash").ImagePositions)

	for _, a := range runwayAliases {
		assert.Equal(t, a == "veo-3.1" || a == "veo-3.1-fast", m(a).NegativePrompt, a)
	}
}

func TestHappyWanLipsyncModels(t *testing.T) {
	r := mustLoad(t)

	// Only the two HappyWan models carry an audio reference.
	for alias, m := range r.All() {
		want := alias == "happywan" || alias == "happywan-prime"
		assert.Equal(t, want, m.AudioRef, alias)
	}

	def, ok := r.DefaultLipsyncFor("runway")
	require.True(t, ok)
	assert.Equal(t, "happywan", def)
	assert.Equal(t, []string{"runway"}, r.LipsyncProviders())
	_, ok = r.DefaultLipsyncFor("gemini")
	assert.False(t, ok)

	cases := []struct {
		alias, api        string
		p480, p720, p1080 float64
	}{
		{"happywan", "happywan", 0.05, 0.10, 0.20},
		{"happywan-prime", "happywan_prime", 0.068, 0.14, 0.28},
	}
	// resolution → aspect → ratio, from the schema's size list.
	ratios := map[string]map[string]string{
		"480p":  {"16:9": "854:480", "9:16": "480:854", "1:1": "640:640"},
		"720p":  {"16:9": "1280:720", "9:16": "720:1280", "1:1": "960:960"},
		"1080p": {"16:9": "1920:1080", "9:16": "1080:1920", "1:1": "1440:1440"},
	}
	for _, c := range cases {
		m, ok := r.Lookup(c.alias)
		require.True(t, ok, c.alias)
		assert.Equal(t, "runway", m.Provider)
		assert.Equal(t, c.api, m.APIID)
		assert.True(t, IsVideo(m))
		assert.Equal(t, "720p", DefaultResolution(m), "lipsync default resolution")
		assert.InDelta(t, c.p480, VideoPricePerSec(m, "480p"), 1e-9)
		assert.InDelta(t, c.p720, VideoPricePerSec(m, "720p"), 1e-9)
		assert.InDelta(t, c.p1080, VideoPricePerSec(m, "1080p"), 1e-9)
		assert.Equal(t, RefFieldPromptImage, m.RefField)
		assert.Zero(t, m.MinCost)

		lo, hi, ok := DurationRange(m)
		require.True(t, ok)
		assert.Equal(t, 2, lo)
		assert.Equal(t, 45, hi)
		assert.Len(t, m.Durations, 44, "2..45")
		assert.NoError(t, ValidateDuration(m, "2"))
		assert.NoError(t, ValidateDuration(m, "45"))
		assert.Error(t, ValidateDuration(m, "1"))
		assert.Error(t, ValidateDuration(m, "46"))

		// Reference mode (lip-sync) uses explicit ratios, never frame_ratios.
		for res, byAspect := range ratios {
			for asp, want := range byAspect {
				got, follows, err := VideoRatio(m, res, asp, false)
				require.NoError(t, err, "%s %s %s", c.alias, res, asp)
				assert.Equal(t, want, got, "%s %s %s", c.alias, res, asp)
				assert.False(t, follows)
			}
		}
		// Keyframe mode follows the frame, as with Wan 3.
		got, follows, err := VideoRatio(m, "720p", "9:16", true)
		require.NoError(t, err)
		assert.Equal(t, "auto_720p", got)
		assert.True(t, follows)
	}

	// 4 s of 480p lip-sync = 20 credits, the live cost.
	hw, _ := r.Lookup("happywan")
	assert.InDelta(t, 0.20, EstimateVideoCost(hw, "480p", "4"), 1e-9)
	assert.InDelta(t, 0.40, EstimateVideoCost(hw, "720p", "4"), 1e-9)
}

func TestDurationRange(t *testing.T) {
	lo, hi, ok := DurationRange(Model{Durations: []string{"5", "3", "10", "x"}})
	assert.True(t, ok)
	assert.Equal(t, []int{3, 10}, []int{lo, hi})
	_, _, ok = DurationRange(Model{})
	assert.False(t, ok)
}
