package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/iamnikolie/gengoya/internal/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyedURL(t *testing.T) {
	for _, ok := range []string{
		"https://generativelanguage.googleapis.com/v1beta/models/m/operations/x",
		"https://generativelanguage.googleapis.com/v1beta/files/abc:download?alt=media",
	} {
		_, err := keyedURL(ok, "")
		assert.NoError(t, err, ok)
	}
	for _, bad := range []string{
		"http://generativelanguage.googleapis.com/v1beta/files/abc:download",
		"https://other.test/op",
		"https://generativelanguage.googleapis.com.other.test/op",
		"https://generativelanguage.googleapis.com@other.test/op",
		"https://generativelanguage.googleapis.com:8443/op",
	} {
		_, err := keyedURL(bad, "")
		assert.Error(t, err, bad)
	}
	_, err := keyedURL("http://127.0.0.1:9/files/a", "http://127.0.0.1:9")
	assert.NoError(t, err, "an overridden base is allowed")
}

// keySink counts requests and the ones that carried the Gemini key.
func keySink(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	var hits, keyed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("x-goog-api-key") != "" {
			keyed.Add(1)
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte(`{"done":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits, &keyed
}

func TestVeoPollRefusesForeignOperationURL(t *testing.T) {
	srv, hits, keyed := keySink(t)
	v := NewVeo("AIza-test-key", client.New())
	_, err := v.Poll(context.Background(), srv.URL+"/v1beta/models/m/operations/x")
	require.Error(t, err)
	assert.Zero(t, hits.Load())
	assert.Zero(t, keyed.Load())
}

func TestVideoDownloadRefusesForeignURI(t *testing.T) {
	srv, hits, keyed := keySink(t)
	v := NewVeo("AIza-test-key", client.New())
	_, err := v.Download(context.Background(), srv.URL+"/files/abc:download")
	require.Error(t, err)
	assert.Zero(t, hits.Load())
	assert.Zero(t, keyed.Load())

	// Omni with no base override gets the same pin.
	o := NewOmni("AIza-test-key", client.New())
	_, err = o.Download(context.Background(), srv.URL+"/clip.mp4")
	require.Error(t, err)
	assert.Zero(t, hits.Load())
}

func TestOmniDownloadFromOwnBase(t *testing.T) {
	srv, hits, keyed := keySink(t)
	o := NewOmni("AIza-test-key", client.New())
	o.Base = srv.URL
	_, err := o.Download(context.Background(), srv.URL+"/clip.mp4")
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())
	assert.Equal(t, int32(1), keyed.Load())
}
