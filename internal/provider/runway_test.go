package provider

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iamnikolie/gengoya/internal/client"
	"github.com/iamnikolie/gengoya/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testTaskID  = "1b9d6bcd-bbfd-4b2d-9b5d-ab8dfbbd4bed"
	testRWKey   = "key_0123456789abcdef0123456789abcdef"
	pngMagic    = "\x89PNG\r\n\x1a\n"
	jpegMagic   = "\xff\xd8\xff\xe0\x00\x10JFIF"
	firstB64    = "data:image/png;base64," // + base64(pngMagic+"first")
	runwayStart = `{"id":"` + testTaskID + `"}`
)

func rwModel(t *testing.T, alias string) registry.Model {
	t.Helper()
	r, err := registry.Load("")
	require.NoError(t, err)
	m, ok := r.Lookup(alias)
	require.True(t, ok, alias)
	require.Equal(t, "runway", m.Provider)
	return m
}

func pngURI(tag string) string {
	return firstB64 + base64.StdEncoding.EncodeToString([]byte(pngMagic+tag))
}

func pngBytes(tag string) []byte { return []byte(pngMagic + tag) }

func buildRW(t *testing.T, r VideoRequest) RunwayCall {
	t.Helper()
	c, err := BuildRunwayRequest(r)
	require.NoError(t, err)
	return c
}

func TestBuildRunwaySeedanceTextOnly(t *testing.T) {
	c := buildRW(t, VideoRequest{
		Model: rwModel(t, "seedance-2.5"), Prompt: "a fox",
		Resolution: "720p", Aspect: "16:9", Duration: "5",
	})
	assert.Equal(t, "/v1/text_to_video", c.Path)
	assert.JSONEq(t, `{"duration":5,"model":"seedance2_5","promptText":"a fox","ratio":"1280:720"}`, string(c.Body))
	// Exact bytes, too: the field set is the whole contract.
	assert.Equal(t, `{"duration":5,"model":"seedance2_5","promptText":"a fox","ratio":"1280:720"}`, string(c.Body))

	// Resolution + aspect select the ratio; duration stays an integer.
	c = buildRW(t, VideoRequest{
		Model: rwModel(t, "seedance-2.5"), Prompt: "a fox",
		Resolution: "4k", Aspect: "9:16", Duration: "12",
	})
	assert.Equal(t, `{"duration":12,"model":"seedance2_5","promptText":"a fox","ratio":"2160:3840"}`, string(c.Body))

	// Omitted resolution/aspect/duration fall back to registry defaults / API default.
	c = buildRW(t, VideoRequest{Model: rwModel(t, "seedance-2.5-flash"), Prompt: "a fox"})
	assert.Equal(t, `{"model":"seedance2_5_flash","promptText":"a fox","ratio":"1280:720"}`, string(c.Body))
}

func TestBuildRunwaySeedanceFirstAndLastFrame(t *testing.T) {
	c := buildRW(t, VideoRequest{
		Model: rwModel(t, "seedance-2.5"), Prompt: "morph",
		Resolution: "720p", Aspect: "16:9", Duration: "6",
		Image: pngBytes("first"), ImageName: "a.png",
		LastFrame: pngBytes("last"), LastFrameName: "b.png",
	})
	assert.Equal(t, "/v1/image_to_video", c.Path)
	want := `{"duration":6,"model":"seedance2_5","promptImage":[` +
		`{"uri":"` + pngURI("first") + `","position":"first"},` +
		`{"uri":"` + pngURI("last") + `","position":"last"}],` +
		`"promptText":"morph","ratio":"1280:720"}`
	assert.Equal(t, want, string(c.Body))

	// First frame alone keeps the array form with position first.
	c = buildRW(t, VideoRequest{
		Model: rwModel(t, "seedance-2.5"), Prompt: "go",
		Resolution: "720p", Aspect: "16:9",
		Image: pngBytes("first"), ImageName: "a.png",
	})
	assert.Equal(t, `{"model":"seedance2_5","promptImage":[{"uri":"`+pngURI("first")+`","position":"first"}],"promptText":"go","ratio":"1280:720"}`, string(c.Body))
}

func TestBuildRunwaySeedanceRefs(t *testing.T) {
	c := buildRW(t, VideoRequest{
		Model: rwModel(t, "seedance-2.5"), Prompt: "both of them",
		Resolution: "720p", Aspect: "9:16", Duration: "5",
		RefImages:     [][]byte{pngBytes("r1"), []byte(jpegMagic + "r2")},
		RefImageNames: []string{"r1.png", "r2.jpg"},
	})
	assert.Equal(t, "/v1/image_to_video", c.Path, "promptImage entries without position are the reference mode")
	want := `{"duration":5,"model":"seedance2_5","promptImage":[` +
		`{"uri":"` + pngURI("r1") + `"},` +
		`{"uri":"data:image/jpeg;base64,` + base64.StdEncoding.EncodeToString([]byte(jpegMagic+"r2")) + `"}],` +
		`"promptText":"both of them","ratio":"720:1280"}`
	assert.Equal(t, want, string(c.Body))
	assert.NotContains(t, string(c.Body), "position")
}

func TestBuildRunwayKlingReferences(t *testing.T) {
	m := rwModel(t, "kling-4")

	// --ref alone: image_to_video would demand a first frame, so it rides text_to_video.
	c := buildRW(t, VideoRequest{
		Model: m, Prompt: "the two of them", Resolution: "1080p", Aspect: "16:9", Duration: "8",
		RefImages: [][]byte{pngBytes("r1"), pngBytes("r2")}, RefImageNames: []string{"1.png", "2.png"},
	})
	assert.Equal(t, "/v1/text_to_video", c.Path)
	assert.Equal(t, `{"duration":8,"model":"kling_4","promptText":"the two of them","ratio":"1920:1080","references":[{"uri":"`+pngURI("r1")+`"},{"uri":"`+pngURI("r2")+`"}]}`, string(c.Body))

	// --image + --ref: bare first-frame string, references beside it, auto_* ratio.
	c = buildRW(t, VideoRequest{
		Model: m, Prompt: "animate", Resolution: "720p", Aspect: "16:9", Duration: "5",
		Image: pngBytes("first"), ImageName: "f.png",
		RefImages: [][]byte{pngBytes("r1")}, RefImageNames: []string{"1.png"},
	})
	assert.Equal(t, "/v1/image_to_video", c.Path)
	assert.Equal(t, `{"duration":5,"model":"kling_4","promptImage":"`+pngURI("first")+`","promptText":"animate","ratio":"auto_720p","references":[{"uri":"`+pngURI("r1")+`"}]}`, string(c.Body))

	// Flash: first frame is [{uri, position:first}] (position is required there).
	c = buildRW(t, VideoRequest{
		Model: rwModel(t, "kling-4-flash"), Prompt: "animate", Resolution: "720p", Aspect: "9:16", Duration: "4",
		Image: pngBytes("first"), ImageName: "f.png",
	})
	assert.Equal(t, `{"duration":4,"model":"kling_4_flash","promptImage":[{"uri":"`+pngURI("first")+`","position":"first"}],"promptText":"animate","ratio":"auto_720p"}`, string(c.Body))
	c = buildRW(t, VideoRequest{Model: rwModel(t, "kling-4-flash"), Prompt: "x", Resolution: "720p", Aspect: "21:9"})
	assert.Equal(t, `{"model":"kling_4_flash","promptText":"x","ratio":"1464:628"}`, string(c.Body))
}

func TestBuildRunwayWan(t *testing.T) {
	m := rwModel(t, "wan-3")
	// Keyframe mode must use auto_*; reference mode keeps explicit sizes.
	c := buildRW(t, VideoRequest{Model: m, Prompt: "x", Resolution: "480p", Aspect: "16:9", Image: pngBytes("f"), ImageName: "f.png"})
	assert.Contains(t, string(c.Body), `"ratio":"auto_480p"`)
	c = buildRW(t, VideoRequest{Model: m, Prompt: "x", Resolution: "480p", Aspect: "9:16", RefImages: [][]byte{pngBytes("r")}, RefImageNames: []string{"r.png"}})
	assert.Equal(t, "/v1/image_to_video", c.Path)
	assert.Contains(t, string(c.Body), `"ratio":"480:832"`)
	assert.Contains(t, string(c.Body), `"promptImage":[{"uri":"`+pngURI("r")+`"}]`)
}

func TestBuildRunwayVeoNegative(t *testing.T) {
	c := buildRW(t, VideoRequest{
		Model: rwModel(t, "veo-3.1"), Prompt: "rain on a window", NegativePrompt: "text, watermark",
		Resolution: "1080p", Aspect: "9:16", Duration: "8",
	})
	assert.Equal(t, "/v1/text_to_video", c.Path)
	assert.Equal(t, `{"duration":8,"model":"veo3.1","negativePrompt":"text, watermark","promptText":"rain on a window","ratio":"1080:1920"}`, string(c.Body))

	// Veo i2v: first+last as keyframes; the API's model id has a dot / underscore.
	c = buildRW(t, VideoRequest{
		Model: rwModel(t, "veo-3.1-fast"), Prompt: "x", Resolution: "720p", Aspect: "16:9", Duration: "4",
		Image: pngBytes("a"), ImageName: "a.png", LastFrame: pngBytes("b"), LastFrameName: "b.png",
	})
	assert.Equal(t, "/v1/image_to_video", c.Path)
	assert.Contains(t, string(c.Body), `"model":"veo3.1_fast"`)
	assert.Contains(t, string(c.Body), `"position":"last"`)
	assert.Contains(t, string(c.Body), `"ratio":"1280:720"`)
}

func TestBuildRunwayOnlySchemaFields(t *testing.T) {
	// No audio, seed, outputFormat, draft, hdr...: models keep their defaults.
	allowed := map[string]bool{"model": true, "promptText": true, "ratio": true, "duration": true, "promptImage": true, "references": true, "negativePrompt": true}
	for _, alias := range []string{"seedance-2.5", "seedance-2.5-flash", "kling-4", "kling-4-flash", "wan-3", "veo-3.1", "veo-3.1-fast"} {
		c := buildRW(t, VideoRequest{Model: rwModel(t, alias), Prompt: "x", Duration: rwModel(t, alias).Durations[0]})
		body := decodeOmniBody(t, c.Body)
		for k := range body {
			assert.True(t, allowed[k], "%s sends unexpected field %s", alias, k)
		}
	}
}

func TestBuildRunwayPreCallErrors(t *testing.T) {
	seed := rwModel(t, "seedance-2.5")
	kling := rwModel(t, "kling-4")
	flash := rwModel(t, "kling-4-flash")
	veo := rwModel(t, "veo-3.1")
	img, last, ref := pngBytes("i"), pngBytes("l"), [][]byte{pngBytes("r")}
	refNames := []string{"r.png"}

	cases := []struct {
		name string
		req  VideoRequest
		want string
	}{
		{"person", VideoRequest{Model: veo, Prompt: "x", PersonGeneration: "allow_all"}, "--person is Gemini Veo only"},
		{"delivery", VideoRequest{Model: seed, Prompt: "x", Delivery: "uri"}, "--delivery is Gemini Omni only"},
		{"edit id", VideoRequest{Model: seed, Prompt: "x", PreviousInteraction: "interactions/abc"}, "--edit is Gemini Omni only"},
		{"edit file", VideoRequest{Model: seed, Prompt: "x", EditVideo: []byte("mp4")}, "--edit is Gemini Omni only"},
		{"no prompt", VideoRequest{Model: seed, Prompt: "  "}, "a prompt is required"},
		{"negative on seedance", VideoRequest{Model: seed, Prompt: "x", NegativePrompt: "blur"}, "--negative is not supported by seedance2_5"},
		{"negative on kling", VideoRequest{Model: kling, Prompt: "x", NegativePrompt: "blur"}, "--negative is not supported by kling_4"},
		{"refs on veo", VideoRequest{Model: veo, Prompt: "x", RefImages: ref, RefImageNames: refNames}, "does not take reference images"},
		{"last without first", VideoRequest{Model: seed, Prompt: "x", LastFrame: last}, "--last-frame requires --image"},
		{"last on kling 4", VideoRequest{Model: kling, Prompt: "x", Image: img, LastFrame: last}, "--last-frame is not supported by kling_4"},
		{"last on kling flash", VideoRequest{Model: flash, Prompt: "x", Image: img, LastFrame: last}, "--last-frame is not supported by kling_4_flash"},
		{"refs mixed with first frame (seedance)", VideoRequest{Model: seed, Prompt: "x", Image: img, RefImages: ref, RefImageNames: refNames}, "separate modes"},
		{"refs mixed with keyframes (wan)", VideoRequest{Model: rwModel(t, "wan-3"), Prompt: "x", Image: img, LastFrame: last, RefImages: ref, RefImageNames: refNames}, "separate modes"},
		{"too many refs", VideoRequest{Model: flash, Prompt: "x", RefImages: make([][]byte, 11)}, "at most 10 reference images"},
		{"bad duration", VideoRequest{Model: seed, Prompt: "x", Duration: "five"}, "not a whole number of seconds"},
		{"unmapped aspect", VideoRequest{Model: veo, Prompt: "x", Resolution: "720p", Aspect: "1:1"}, "no ratio for aspect"},
		{"unmapped resolution", VideoRequest{Model: kling, Prompt: "x", Resolution: "4k", Aspect: "16:9"}, "no ratio mapping for resolution"},
	}
	for _, c := range cases {
		_, err := BuildRunwayRequest(c.req)
		require.Error(t, err, c.name)
		assert.Contains(t, err.Error(), c.want, c.name)
	}

	// Kling refs ride beside a first frame: that combination is fine.
	_, err := BuildRunwayRequest(VideoRequest{Model: kling, Prompt: "x", Image: img, RefImages: ref, RefImageNames: refNames})
	assert.NoError(t, err)
}

func TestCheckVideoRequestDispatch(t *testing.T) {
	// Runway models go through the Runway builder, Omni and Veo through theirs.
	assert.ErrorContains(t, CheckVideoRequest(VideoRequest{Model: rwModel(t, "veo-3.1"), Prompt: "x", PersonGeneration: "allow_all"}), "Gemini Veo only")
	assert.ErrorContains(t, CheckVideoRequest(VideoRequest{Model: omniModel(), Prompt: "x", NegativePrompt: "n"}), "Omni")
	assert.NoError(t, CheckVideoRequest(VideoRequest{Model: veoModel(), Prompt: "x"}))
	assert.NoError(t, CheckVideoRequest(VideoRequest{Model: rwModel(t, "wan-3"), Prompt: "x"}))
}

func TestParseRunwayStart(t *testing.T) {
	op, err := ParseRunwayStart([]byte(runwayStart))
	require.NoError(t, err)
	assert.Equal(t, "runway/tasks/"+testTaskID, op)

	// The POST also reports an estimate; it is ignored.
	op, err = ParseRunwayStart([]byte(`{"id":"` + testTaskID + `","estimatedCost":{"credits":150}}`))
	require.NoError(t, err)
	assert.Equal(t, OperationPrefixRunway+testTaskID, op)

	for _, bad := range []string{`{}`, `{"id":""}`, `{"id":"../../x"}`, `not json`, `{"error":"bad"}`} {
		_, err := ParseRunwayStart([]byte(bad))
		assert.Error(t, err, bad)
	}
}

func TestParseRunwayTaskStatuses(t *testing.T) {
	for _, s := range []string{"PENDING", "THROTTLED", "RUNNING"} {
		op, err := ParseRunwayTask([]byte(`{"id":"` + testTaskID + `","status":"` + s + `","progress":0.4,"estimatedCost":{"credits":150}}`))
		require.NoError(t, err, s)
		assert.False(t, op.Done, "%s is still waiting", s)
		assert.Empty(t, op.Error, s)
		assert.Empty(t, op.URIs, s)
		assert.Zero(t, op.CostUSD, "no realized cost before success")
		assert.Equal(t, OperationPrefixRunway+testTaskID, op.Name)
	}

	op, err := ParseRunwayTask([]byte(`{"id":"` + testTaskID + `","status":"SUCCEEDED","output":["https://cdn.example/a.mp4","https://cdn.example/b.mp4"],"cost":{"credits":150}}`))
	require.NoError(t, err)
	assert.True(t, op.Done)
	assert.Empty(t, op.Error)
	assert.Equal(t, []string{"https://cdn.example/a.mp4"}, op.URIs, "output[0] only")
	assert.InDelta(t, 1.50, op.CostUSD, 1e-9, "credits/100")
	assert.Equal(t, CostSourceUsage, op.CostSource)

	// SUCCEEDED without cost keeps the registry estimate (CostSource empty).
	op, err = ParseRunwayTask([]byte(`{"status":"SUCCEEDED","output":["https://cdn.example/a.mp4"]}`))
	require.NoError(t, err)
	assert.Empty(t, op.CostSource)

	op, err = ParseRunwayTask([]byte(`{"status":"SUCCEEDED","output":[]}`))
	require.NoError(t, err)
	assert.True(t, op.Done)
	assert.Contains(t, op.Error, "no output URL")

	op, err = ParseRunwayTask([]byte(`{"status":"FAILED","failureCode":"SAFETY.INPUT.TEXT","failure":"Your prompt was flagged"}`))
	require.NoError(t, err)
	assert.True(t, op.Done)
	assert.Contains(t, op.Error, "FAILED")
	assert.Contains(t, op.Error, "SAFETY.INPUT.TEXT")
	assert.Contains(t, op.Error, "Your prompt was flagged")

	op, err = ParseRunwayTask([]byte(`{"status":"CANCELLED"}`))
	require.NoError(t, err)
	assert.True(t, op.Done)
	assert.Equal(t, "task CANCELLED", op.Error)

	// A failure that was still billed says so, and carries no usage cost.
	op, err = ParseRunwayTask([]byte(`{"status":"FAILED","failureCode":"INTERNAL","cost":{"credits":30}}`))
	require.NoError(t, err)
	assert.Contains(t, op.Error, "billed")
	assert.Contains(t, op.Error, "$0.30")

	_, err = ParseRunwayTask([]byte(`{"status":"SOMETHING_NEW"}`))
	assert.ErrorContains(t, err, "unexpected task status")
	_, err = ParseRunwayTask([]byte(`<html>`))
	assert.Error(t, err)
}

func TestRunwayTaskIDRouting(t *testing.T) {
	id, err := RunwayTaskID("runway/tasks/" + testTaskID)
	require.NoError(t, err)
	assert.Equal(t, testTaskID, id)
	id, err = RunwayTaskID(testTaskID) // bare uuid
	require.NoError(t, err)
	assert.Equal(t, testTaskID, id)

	for _, bad := range []string{
		"", "runway/tasks/", "runway/tasks/../../v1/organization",
		"interactions/v1_abc", "models/veo/operations/x",
		"https://evil.test/v1/tasks/" + testTaskID,
		"runway/tasks/" + testTaskID + "/../x", "runway/tasks/" + testTaskID + "?x=1",
	} {
		_, err := RunwayTaskID(bad)
		assert.Error(t, err, bad)
	}
}

// ---- HTTP, against httptest servers (no real network) ----

type rwAPI struct {
	srv     *httptest.Server
	mu      sync.Mutex
	posts   []string // path + " " + body
	auths   []string
	vers    []string
	getN    int
	status  []string // statuses returned by successive GETs
	cdnURL  string
	failure string
}

func newRWAPI(t *testing.T, statuses ...string) *rwAPI {
	t.Helper()
	a := &rwAPI{status: statuses}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.auths = append(a.auths, r.Header.Get("Authorization"))
		a.vers = append(a.vers, r.Header.Get("X-Runway-Version"))
		switch {
		case r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			a.posts = append(a.posts, r.URL.Path+" "+string(b))
			_, _ = w.Write([]byte(runwayStart))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/"+testTaskID:
			i := a.getN
			if i >= len(a.status) {
				i = len(a.status) - 1
			}
			a.getN++
			switch a.status[i] {
			case "SUCCEEDED":
				_, _ = w.Write([]byte(`{"id":"` + testTaskID + `","status":"SUCCEEDED","output":["` + a.cdnURL + `/clip.mp4?sig=abc"],"cost":{"credits":150}}`))
			case "FAILED":
				_, _ = w.Write([]byte(`{"id":"` + testTaskID + `","status":"FAILED","failureCode":"INTERNAL.BAD_OUTPUT.CODE01","failure":"` + a.failure + `"}`))
			default:
				_, _ = w.Write([]byte(`{"id":"` + testTaskID + `","status":"` + a.status[i] + `"}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(a.srv.Close)
	return a
}

type cdn struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hdrs []http.Header
	body []byte
	ct   string
}

func newCDN(t *testing.T, body []byte, ct string) *cdn {
	t.Helper()
	c := &cdn{body: body, ct: ct}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.hdrs = append(c.hdrs, r.Header.Clone())
		c.mu.Unlock()
		w.Header().Set("Content-Type", c.ct)
		_, _ = w.Write(c.body)
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func testRunway(a *rwAPI) *Runway {
	hc := client.New()
	hc.RetryWait = time.Millisecond
	rw := NewRunway(testRWKey, hc)
	rw.Base = a.srv.URL
	rw.MinPoll = 0
	return rw
}

func TestRunwayEndToEndKeyStaysOnAPIHost(t *testing.T) {
	clip := []byte("fake-mp4-bytes")
	cd := newCDN(t, clip, "video/mp4")
	api := newRWAPI(t, "PENDING", "THROTTLED", "RUNNING", "SUCCEEDED")
	api.cdnURL = cd.srv.URL
	rw := testRunway(api)
	ctx := context.Background()

	op, err := rw.Start(ctx, VideoRequest{Model: rwModel(t, "seedance-2.5-flash"), Prompt: "a fox", Resolution: "720p", Aspect: "16:9", Duration: "5"})
	require.NoError(t, err)
	assert.Equal(t, "runway/tasks/"+testTaskID, op)
	require.Len(t, api.posts, 1)
	assert.Equal(t, `/v1/text_to_video {"duration":5,"model":"seedance2_5_flash","promptText":"a fox","ratio":"1280:720"}`, api.posts[0])

	var ticks int
	done, err := rw.Wait(ctx, op, time.Millisecond, func(time.Duration, VideoOperation) { ticks++ })
	require.NoError(t, err)
	assert.Equal(t, 4, ticks, "PENDING, THROTTLED and RUNNING all keep waiting")
	assert.True(t, done.Done)
	assert.InDelta(t, 1.50, done.CostUSD, 1e-9)
	assert.Equal(t, CostSourceUsage, done.CostSource)
	require.Len(t, done.URIs, 1)

	vid, err := rw.Download(ctx, done.URIs[0])
	require.NoError(t, err)
	assert.Equal(t, clip, vid.Data)
	assert.Equal(t, "video/mp4", vid.MimeType)

	// Every API call carried the bearer key and the version header...
	require.NotEmpty(t, api.auths)
	for i := range api.auths {
		assert.Equal(t, "Bearer "+testRWKey, api.auths[i])
		assert.Equal(t, "2024-11-06", api.vers[i])
	}
	// ...and the CDN request carried no credential of any kind.
	require.Len(t, cd.hdrs, 1)
	for k, v := range cd.hdrs[0] {
		assert.NotContains(t, strings.ToLower(k), "authorization")
		assert.NotContains(t, strings.ToLower(k), "api-key")
		assert.NotContains(t, strings.ToLower(k), "runway")
		for _, vv := range v {
			assert.NotContains(t, vv, testRWKey, "header %s", k)
		}
	}
}

func TestRunwayWaitReportsFailure(t *testing.T) {
	api := newRWAPI(t, "RUNNING", "FAILED")
	api.failure = "Generation failed, please retry"
	rw := testRunway(api)
	_, err := rw.Wait(context.Background(), "runway/tasks/"+testTaskID, time.Millisecond, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "INTERNAL.BAD_OUTPUT.CODE01")
	assert.Contains(t, err.Error(), "Generation failed, please retry")
}

func TestRunwayWaitHonoursMinPoll(t *testing.T) {
	api := newRWAPI(t, "RUNNING", "SUCCEEDED")
	rw := testRunway(api)
	rw.MinPoll = 80 * time.Millisecond
	start := time.Now()
	_, err := rw.Wait(context.Background(), "runway/tasks/"+testTaskID, time.Millisecond, nil)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, time.Since(start), 80*time.Millisecond, "a too-short interval is raised to the floor")
	assert.Equal(t, runwayMinPoll, NewRunway("k", nil).MinPoll, "the default floor is the docs' 5 s")
}

func TestRunwayPollRefusesForeignOperation(t *testing.T) {
	api := newRWAPI(t, "RUNNING")
	rw := testRunway(api)
	for _, bad := range []string{"interactions/v1_abc", "https://evil.test/x", "runway/tasks/../../v1/x"} {
		_, err := rw.Poll(context.Background(), bad)
		assert.Error(t, err, bad)
	}
	assert.Zero(t, api.getN)
	assert.Empty(t, api.auths, "the key never left the process")
}

func TestRunwayDownloadURLRules(t *testing.T) {
	cd := newCDN(t, []byte("x"), "video/mp4")
	hc := client.New()

	// Production provider (no Base override): https only, so a plain-http or
	// odd-scheme URL is refused before any request.
	rw := NewRunway(testRWKey, hc)
	for _, bad := range []string{cd.srv.URL + "/c.mp4", "file:///etc/passwd", "ftp://x/y", "//cdn/x", ""} {
		_, err := rw.Download(context.Background(), bad)
		assert.Error(t, err, bad)
	}
	assert.Empty(t, cd.hdrs)

	// A CDN that answers with JSON/text is an error page, not a clip.
	bad := newCDN(t, []byte(`{"error":"expired"}`), "application/json")
	rw.Base = "http://test.invalid"
	_, err := rw.Download(context.Background(), bad.srv.URL+"/c.mp4")
	assert.ErrorContains(t, err, "expected video")

	// A generic content type is normalised to mp4 (the default container).
	oct := newCDN(t, []byte("mp4data"), "application/octet-stream")
	v, err := rw.Download(context.Background(), oct.srv.URL+"/c.mp4")
	require.NoError(t, err)
	assert.Equal(t, "video/mp4", v.MimeType)
}

func TestRunwayStartDoesNotRetry5xx(t *testing.T) {
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	hc := client.New()
	hc.RetryWait = time.Millisecond
	rw := NewRunway(testRWKey, hc)
	rw.Base = srv.URL
	_, err := rw.Start(context.Background(), VideoRequest{Model: rwModel(t, "wan-3"), Prompt: "x", Duration: "5"})
	require.Error(t, err)
	assert.Equal(t, 1, n, "a billed POST is never repeated")
	assert.Contains(t, err.Error(), "not retried")
}

func TestRunwayStartRefusedFlagsNeverHitTheAPI(t *testing.T) {
	api := newRWAPI(t, "RUNNING")
	rw := testRunway(api)
	_, err := rw.Start(context.Background(), VideoRequest{Model: rwModel(t, "seedance-2.5"), Prompt: "x", NegativePrompt: "blur"})
	require.Error(t, err)
	assert.Empty(t, api.posts)
	assert.Empty(t, api.auths)
}

func wavBytes(tag string) []byte { return WrapPCMAsWAV([]byte(tag), 24000, 1, 16) }

func TestBuildRunwayLipsync(t *testing.T) {
	// The live-proven shape: reference mode, no position, referenceAudio, integer duration.
	c := buildRW(t, VideoRequest{
		Model:      rwModel(t, "happywan"),
		Prompt:     "Image 1 shows the character. The character speaks the line from Audio 1.",
		Resolution: "480p", Aspect: "9:16", Duration: "4",
		RefImages: [][]byte{[]byte(jpegMagic + "frame")}, RefImageNames: []string{"frame.jpg"},
		RefAudio: [][]byte{wavBytes("line")}, RefAudioNames: []string{"line.wav"},
	})
	assert.Equal(t, "/v1/image_to_video", c.Path)
	want := `{"duration":4,"model":"happywan",` +
		`"promptImage":[{"uri":"data:image/jpeg;base64,` + base64.StdEncoding.EncodeToString([]byte(jpegMagic+"frame")) + `"}],` +
		`"promptText":"Image 1 shows the character. The character speaks the line from Audio 1.",` +
		`"ratio":"480:854",` +
		`"referenceAudio":[{"type":"audio","uri":"data:audio/wav;base64,` + base64.StdEncoding.EncodeToString(wavBytes("line")) + `"}]}`
	assert.Equal(t, want, string(c.Body))
	assert.NotContains(t, string(c.Body), "position", "reference mode: promptImage entries carry no position")
	assert.NotContains(t, string(c.Body), `"audio":`, "the model's own audio flag stays at its default")

	// Prime tier, 720p 16:9.
	c = buildRW(t, VideoRequest{
		Model: rwModel(t, "happywan-prime"), Prompt: "p", Resolution: "720p", Aspect: "16:9", Duration: "10",
		RefImages: [][]byte{pngBytes("f")}, RefImageNames: []string{"f.png"},
		RefAudio: [][]byte{[]byte("mp3data")}, RefAudioNames: []string{"line.mp3"},
	})
	assert.Contains(t, string(c.Body), `"model":"happywan_prime"`)
	assert.Contains(t, string(c.Body), `"ratio":"1280:720"`)
	assert.Contains(t, string(c.Body), `"uri":"data:audio/mpeg;base64,`)
}

func TestRunwayAudioMime(t *testing.T) {
	for name, want := range map[string]string{
		"a.wav": "audio/wav", "A.WAV": "audio/wav", "a.mp3": "audio/mpeg", "a.m4a": "audio/mp4",
		"a.flac": "audio/flac", "a.aac": "audio/aac", "/x/y.z/line.wav": "audio/wav",
		"a.ogg": "", "a.txt": "", "wav": "", "": "",
	} {
		assert.Equal(t, want, RunwayAudioMime(name), name)
	}
}

func TestBuildRunwayAudioErrors(t *testing.T) {
	hw := rwModel(t, "happywan")
	frame, line := [][]byte{pngBytes("f")}, [][]byte{wavBytes("l")}
	base := VideoRequest{Model: hw, Prompt: "p", Resolution: "720p", Aspect: "9:16", Duration: "4",
		RefImages: frame, RefImageNames: []string{"f.png"}, RefAudio: line, RefAudioNames: []string{"l.wav"}}

	cases := []struct {
		name   string
		mutate func(*VideoRequest)
		want   string
	}{
		{"model without audio_ref", func(r *VideoRequest) { r.Model = rwModel(t, "seedance-2.5") }, "does not take an audio reference"},
		{"veo", func(r *VideoRequest) { r.Model = rwModel(t, "veo-3.1") }, "does not take reference images"},
		{"keyframe first", func(r *VideoRequest) { r.Image, r.ImageName, r.RefImages = pngBytes("i"), "i.png", nil }, "needs reference mode"},
		{"keyframe with refs", func(r *VideoRequest) { r.Image, r.ImageName = pngBytes("i"), "i.png" }, "separate modes"},
		{"no image", func(r *VideoRequest) { r.RefImages, r.RefImageNames = nil, nil }, "needs a reference image"},
		{"bad extension", func(r *VideoRequest) { r.RefAudioNames = []string{"l.ogg"} }, "unsupported audio file"},
		{"no extension", func(r *VideoRequest) { r.RefAudioNames = nil }, "unsupported audio file"},
		{"too many", func(r *VideoRequest) {
			r.RefAudio = make([][]byte, 11)
			r.RefAudioNames = make([]string, 11)
		}, "at most 10 audio references"},
	}
	for _, c := range cases {
		r := base
		c.mutate(&r)
		_, err := BuildRunwayRequest(r)
		require.Error(t, err, c.name)
		assert.Contains(t, err.Error(), c.want, c.name)
	}

	_, err := BuildRunwayRequest(base)
	assert.NoError(t, err)
}
