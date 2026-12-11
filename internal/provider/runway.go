package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/gengoya/internal/client"
	"github.com/iamnikolie/gengoya/internal/registry"
)

// Runway Dev (api.dev.runwayml.com) serves several vendors' video models behind
// one key. A job is POST /v1/text_to_video or /v1/image_to_video → {"id"}, then
// GET /v1/tasks/{id} until SUCCEEDED. The "operation" gengoya tracks is
// "runway/tasks/<uuid>". NOT live-verified: built from Runway's OpenAPI
// reference and pricing page (RESEARCH §15).

const (
	runwayBase    = "https://api.dev.runwayml.com"
	runwayVersion = "2024-11-06"

	// OperationPrefixRunway marks a Runway operation name.
	OperationPrefixRunway = "runway/tasks/"

	// runwayMinPoll is the docs' floor: "no updates more frequent than once
	// every five seconds for a given task".
	runwayMinPoll = 5 * time.Second
)

// Task statuses of GET /v1/tasks/{id}.
const (
	runwayPending   = "PENDING"
	runwayThrottled = "THROTTLED"
	runwayRunning   = "RUNNING"
	runwaySucceeded = "SUCCEEDED"
	runwayFailed    = "FAILED"
	runwayCancelled = "CANCELLED"
)

var runwayTaskIDRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// RunwayTaskID extracts the task uuid from "runway/tasks/<uuid>" (or a bare
// uuid). The id is joined into a URL path that carries the API key, so anything
// that is not a plain uuid — a path, a URL, ".." — is refused.
func RunwayTaskID(operation string) (string, error) {
	id := strings.TrimPrefix(strings.TrimSpace(operation), OperationPrefixRunway)
	if !runwayTaskIDRE.MatchString(id) {
		return "", fmt.Errorf("provider.RunwayTaskID: %q is not a Runway task (want runway/tasks/<uuid>)", operation)
	}
	return id, nil
}

// Runway implements VideoProvider against the Runway Dev API.
//
// The key is sent only to the API host (Base). Output URLs are a CDN: they are
// fetched with no credentials at all.
type Runway struct {
	APIKey string
	HTTP   *client.Client

	// Base overrides the API root (tests); "" = the public Runway endpoint. A
	// non-empty Base also lets Download fetch from plain http (httptest CDN).
	Base string
	// MinPoll floors the poll interval; NewRunway sets the docs' 5 s.
	MinPoll time.Duration
}

// NewRunway constructs a Runway video provider.
func NewRunway(apiKey string, httpClient *client.Client) *Runway {
	if httpClient == nil {
		httpClient = client.New()
	}
	return &Runway{APIKey: apiKey, HTTP: httpClient, MinPoll: runwayMinPoll}
}

var _ VideoProvider = (*Runway)(nil)

func (r *Runway) base() string {
	if r.Base != "" {
		return r.Base
	}
	return runwayBase
}

func (r *Runway) headers(withBody bool) map[string]string {
	h := map[string]string{
		"Authorization":    "Bearer " + r.APIKey,
		"X-Runway-Version": runwayVersion,
	}
	if withBody {
		h["Content-Type"] = "application/json"
	}
	return h
}

// RunwayCall is a built start request: the endpoint path and its JSON body.
type RunwayCall struct {
	Path string
	Body []byte
}

const (
	runwayPathText  = "/v1/text_to_video"
	runwayPathImage = "/v1/image_to_video"
)

type runwayImage struct {
	URI      string `json:"uri"`
	Position string `json:"position,omitempty"`
}

func runwayDataURI(data []byte, name string) string {
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") {
		mime = detectContentType(name)
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

type runwayAudio struct {
	Type string `json:"type"`
	URI  string `json:"uri"`
}

// RunwayAudioMime maps an audio file name to the MIME type of its data URI, or
// "" for a type Runway is not known to take (wav, mp3, m4a, flac, aac).
func RunwayAudioMime(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	}
	return ""
}

func hasString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// BuildRunwayRequest builds the start request for r (pure, testable). It owns
// every pre-call refusal, so a flag the model's schema cannot take fails before
// any cost prompt or network call. The wire mapping comes from the model's
// registry entry (ratios, frame_ratios, image_positions, ref_field,
// negative_prompt); only fields the model's schema lists are ever sent.
//
// Endpoint: image_to_video when there is a first frame, or when --ref goes in
// promptImage (Seedance, Wan); otherwise text_to_video. Kling's `references`
// ride beside a first frame on image_to_video, or alone on text_to_video —
// image_to_video would demand a first frame.
func BuildRunwayRequest(r VideoRequest) (RunwayCall, error) {
	const who = "provider.BuildRunwayRequest"
	m := r.Model
	name := m.APIID

	if r.PersonGeneration != "" {
		return RunwayCall{}, fmt.Errorf("%s: --person is Gemini Veo only; Runway models do not take it", who)
	}
	if r.Delivery != "" {
		return RunwayCall{}, fmt.Errorf("%s: --delivery is Gemini Omni only; Runway models do not take it", who)
	}
	if r.PreviousInteraction != "" || len(r.EditVideo) > 0 {
		return RunwayCall{}, fmt.Errorf("%s: --edit is Gemini Omni only; Runway models do not take it", who)
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return RunwayCall{}, fmt.Errorf("%s: a prompt is required", who)
	}
	if r.NegativePrompt != "" && !m.NegativePrompt {
		return RunwayCall{}, fmt.Errorf("%s: --negative is not supported by %s (Runway's Veo models take it); put the negation in the prompt", who, name)
	}

	hasImage, hasLast, nRefs, nAudio := len(r.Image) > 0, len(r.LastFrame) > 0, len(r.RefImages), len(r.RefAudio)
	if hasLast && !hasImage {
		return RunwayCall{}, fmt.Errorf("%s: --last-frame requires --image (first frame)", who)
	}
	if hasLast && !hasString(m.ImagePositions, "last") {
		return RunwayCall{}, fmt.Errorf("%s: --last-frame is not supported by %s (no documented last-frame position in its schema)", who, name)
	}
	if nRefs > 0 {
		if m.RefField == "" {
			return RunwayCall{}, fmt.Errorf("%s: %s does not take reference images (--ref)", who, name)
		}
		if m.MaxRefImages > 0 && nRefs > m.MaxRefImages {
			return RunwayCall{}, fmt.Errorf("%s: %s accepts at most %d reference images, got %d", who, name, m.MaxRefImages, nRefs)
		}
		if m.RefField == registry.RefFieldPromptImage && hasImage {
			return RunwayCall{}, fmt.Errorf("%s: --ref cannot be combined with --image/--last-frame on %s: reference images and keyframes are separate modes", who, name)
		}
	}

	if nAudio > 0 {
		if !m.AudioRef {
			return RunwayCall{}, fmt.Errorf("%s: %s does not take an audio reference (lip-sync models only: happywan, happywan-prime)", who, name)
		}
		if hasImage || hasLast {
			return RunwayCall{}, fmt.Errorf("%s: an audio reference needs reference mode; keyframes (first/last frame) cannot carry it", who)
		}
		if nRefs == 0 {
			return RunwayCall{}, fmt.Errorf("%s: an audio reference needs a reference image (the character who speaks)", who)
		}
		if nAudio > 10 {
			return RunwayCall{}, fmt.Errorf("%s: at most 10 audio references, got %d", who, nAudio)
		}
	}

	body := map[string]any{"model": name, "promptText": r.Prompt}
	if r.NegativePrompt != "" {
		body["negativePrompt"] = r.NegativePrompt
	}
	if r.Duration != "" {
		secs, err := strconv.Atoi(strings.TrimSpace(r.Duration))
		if err != nil || secs <= 0 {
			return RunwayCall{}, fmt.Errorf("%s: duration %q is not a whole number of seconds", who, r.Duration)
		}
		body["duration"] = secs
	}

	refs := make([]runwayImage, 0, nRefs)
	for i, ref := range r.RefImages {
		n := ""
		if i < len(r.RefImageNames) {
			n = r.RefImageNames[i]
		}
		refs = append(refs, runwayImage{URI: runwayDataURI(ref, n)})
	}

	if nAudio > 0 {
		audio := make([]runwayAudio, 0, nAudio)
		for i, a := range r.RefAudio {
			n := ""
			if i < len(r.RefAudioNames) {
				n = r.RefAudioNames[i]
			}
			mime := RunwayAudioMime(n)
			if mime == "" {
				return RunwayCall{}, fmt.Errorf("%s: unsupported audio file %q: use wav, mp3, m4a, flac or aac", who, n)
			}
			audio = append(audio, runwayAudio{Type: "audio", URI: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(a)})
		}
		body["referenceAudio"] = audio
	}

	path := runwayPathText
	switch {
	case hasImage:
		path = runwayPathImage
		first := runwayDataURI(r.Image, r.ImageName)
		switch {
		case len(m.ImagePositions) == 0:
			body["promptImage"] = first // bare first-frame string (Kling 4)
		case hasLast:
			body["promptImage"] = []runwayImage{
				{URI: first, Position: "first"},
				{URI: runwayDataURI(r.LastFrame, r.LastFrameName), Position: "last"},
			}
		default:
			body["promptImage"] = []runwayImage{{URI: first, Position: "first"}}
		}
		if nRefs > 0 {
			body["references"] = refs // Kling: beside the first frame
		}
	case nRefs > 0 && m.RefField == registry.RefFieldPromptImage:
		path = runwayPathImage
		body["promptImage"] = refs
	case nRefs > 0:
		body["references"] = refs
	}

	if len(m.Ratios) > 0 || len(m.FrameRatios) > 0 {
		res := strings.ToLower(r.Resolution)
		if res == "" {
			res = registry.DefaultResolution(m)
		}
		aspect := r.Aspect
		if aspect == "" && len(m.AspectRatios) > 0 {
			aspect = m.AspectRatios[0]
		}
		ratio, _, err := registry.VideoRatio(m, res, aspect, hasImage)
		if err != nil {
			return RunwayCall{}, fmt.Errorf("%s: %w", who, err)
		}
		body["ratio"] = ratio
	}

	b, err := json.Marshal(body)
	if err != nil {
		return RunwayCall{}, fmt.Errorf("%s: %w", who, err)
	}
	return RunwayCall{Path: path, Body: b}, nil
}

// ParseRunwayStart extracts the task id from a start response and returns the
// operation name "runway/tasks/<uuid>".
func ParseRunwayStart(data []byte) (string, error) {
	var resp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", fmt.Errorf("provider.ParseRunwayStart: %w (body: %s)", err, truncate(string(data), 300))
	}
	id, err := RunwayTaskID(resp.ID)
	if err != nil {
		return "", fmt.Errorf("provider.ParseRunwayStart: no task id in response: %s", truncate(string(data), 300))
	}
	return OperationPrefixRunway + id, nil
}

type runwayTask struct {
	ID          string   `json:"id"`
	Status      string   `json:"status"`
	Output      []string `json:"output"`
	Failure     string   `json:"failure"`
	FailureCode string   `json:"failureCode"`
	Cost        *struct {
		Credits float64 `json:"credits"`
	} `json:"cost"`
}

// ParseRunwayTask decodes GET /v1/tasks/{id} (pure, testable). PENDING,
// THROTTLED and RUNNING are all "still waiting"; SUCCEEDED carries output[0] as
// the one URI and the realized cost (credits/100 USD, source "usage"); FAILED
// and CANCELLED become an error naming failureCode and failure.
func ParseRunwayTask(data []byte) (VideoOperation, error) {
	var t runwayTask
	if err := json.Unmarshal(data, &t); err != nil {
		return VideoOperation{}, fmt.Errorf("provider.ParseRunwayTask: %w (body: %s)", err, truncate(string(data), 300))
	}
	op := VideoOperation{}
	if t.ID != "" {
		op.Name = OperationPrefixRunway + t.ID
	}
	if t.Cost != nil {
		op.CostUSD, op.CostSource = t.Cost.Credits/100, CostSourceUsage
	}
	status := strings.ToUpper(strings.TrimSpace(t.Status))
	switch status {
	case runwayPending, runwayThrottled, runwayRunning:
		op.CostUSD, op.CostSource = 0, ""
	case runwaySucceeded:
		op.Done = true
		if len(t.Output) == 0 || t.Output[0] == "" {
			op.Error = "task SUCCEEDED but returned no output URL: " + truncate(string(data), 300)
		} else {
			op.URIs = []string{t.Output[0]}
		}
	case runwayFailed, runwayCancelled:
		op.Done = true
		op.Error = runwayFailure(status, t.FailureCode, t.Failure) + billedNote(op)
		op.CostUSD, op.CostSource = 0, ""
	default:
		return VideoOperation{}, fmt.Errorf("provider.ParseRunwayTask: unexpected task status %q: %s", t.Status, truncate(string(data), 300))
	}
	return op, nil
}

func runwayFailure(status, code, failure string) string {
	msg := "task " + status
	if code != "" {
		msg += " [" + code + "]"
	}
	if failure != "" {
		msg += ": " + failure
	}
	return msg
}

// Start submits the task and returns "runway/tasks/<uuid>".
func (r *Runway) Start(ctx context.Context, req VideoRequest) (string, error) {
	call, err := BuildRunwayRequest(req)
	if err != nil {
		return "", err
	}
	// One generation per call: never re-POST on 5xx (see client.DoOnce).
	resp, _, err := r.HTTP.DoOnce(ctx, http.MethodPost, r.base()+call.Path, call.Body, r.headers(true))
	if err != nil {
		if code := httpStatus(err); code >= 500 {
			return "", fmt.Errorf("provider.Runway.Start: %w (not retried: the server may already have started and billed the task — check Runway usage before re-running)", err)
		}
		return "", fmt.Errorf("provider.Runway.Start: %w", err)
	}
	return ParseRunwayStart(resp)
}

// Poll fetches the task state once.
func (r *Runway) Poll(ctx context.Context, operation string) (VideoOperation, error) {
	id, err := RunwayTaskID(operation)
	if err != nil {
		return VideoOperation{}, err
	}
	resp, _, err := r.HTTP.Do(ctx, http.MethodGet, r.base()+"/v1/tasks/"+id, nil, r.headers(false))
	if err != nil {
		return VideoOperation{}, fmt.Errorf("provider.Runway.Poll: %w", err)
	}
	op, err := ParseRunwayTask(resp)
	if err != nil {
		return VideoOperation{}, err
	}
	op.Name = OperationPrefixRunway + id
	return op, nil
}

// Wait polls until the task is done, ctx is cancelled, or it fails. The
// interval never drops below MinPoll (Runway's 5 s guidance).
func (r *Runway) Wait(ctx context.Context, operation string, interval time.Duration, onTick func(elapsed time.Duration, op VideoOperation)) (VideoOperation, error) {
	if interval < r.MinPoll {
		interval = r.MinPoll
	}
	return waitLoop(ctx, "Runway", operation, interval, r.Poll, onTick)
}

// Download fetches an output URL. Those URLs are an expiring CDN, not the API:
// the request carries no Authorization (nor any other credential), whatever
// host the URL names. Only https is fetched (plain http only against an
// overridden test Base).
func (r *Runway) Download(ctx context.Context, uri string) (Video, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Host == "" || !(u.Scheme == "https" || (r.Base != "" && u.Scheme == "http")) {
		return Video{}, fmt.Errorf("provider.Runway.Download: refusing output URL %q: want an https URL", truncate(uri, 120))
	}
	vid, err := fetchVideo(ctx, r.HTTP, "Runway", uri, uri, nil)
	if err != nil {
		return Video{}, err
	}
	if !strings.HasPrefix(vid.MimeType, "video/") {
		vid.MimeType = "video/mp4" // CDNs often serve application/octet-stream
	}
	return vid, nil
}
