package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var keyed = map[string]string{
	"x-goog-api-key": "AIza-test-key-value",
	"Authorization":  "Bearer sk-test-key-value",
}

// sink records whether any request reached it and whether one carried a key.
func sink(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	var hits, withKey atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("x-goog-api-key") != "" || r.Header.Get("Authorization") != "" {
			withKey.Add(1)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits, &withKey
}

func redirector(t *testing.T, tls bool, to string) *httptest.Server {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, to+r.URL.Path, http.StatusFound)
	})
	var srv *httptest.Server
	if tls {
		srv = httptest.NewTLSServer(h)
	} else {
		srv = httptest.NewServer(h)
	}
	t.Cleanup(srv.Close)
	return srv
}

func TestRedirectToOtherHostDropsKeys(t *testing.T) {
	dst, hits, withKey := sink(t)
	src := redirector(t, false, dst.URL)

	c := New()
	_, _, err := c.Do(context.Background(), http.MethodGet, src.URL+"/files/a", nil, keyed)
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load(), "redirect followed")
	assert.Zero(t, withKey.Load(), "key must not reach another host")

	_, _, err = c.DoBinary(context.Background(), http.MethodGet, src.URL+"/files/a", keyed)
	require.NoError(t, err)
	assert.Zero(t, withKey.Load(), "binary download must not carry the key either")
}

func TestRedirectOnSameHostKeepsKeys(t *testing.T) {
	var withKey atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/end", http.StatusFound)
			return
		}
		if r.Header.Get("x-goog-api-key") != "" {
			withKey.Add(1)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	_, _, err := New().Do(context.Background(), http.MethodGet, srv.URL+"/start", nil, keyed)
	require.NoError(t, err)
	assert.Equal(t, int32(1), withKey.Load())
}

func TestRedirectHTTPSToHTTPRefused(t *testing.T) {
	dst, hits, withKey := sink(t)
	src := redirector(t, true, dst.URL)

	c := New()
	c.http.Transport = src.Client().Transport
	_, _, err := c.Do(context.Background(), http.MethodGet, src.URL+"/files/a", nil, keyed)
	require.Error(t, err)
	assert.Zero(t, hits.Load(), "plain-http target must not be contacted")
	assert.Zero(t, withKey.Load())
}

func TestRedactExactSecret(t *testing.T) {
	c := New()
	c.AddSecret("AQ.newStyleKey_0123456789")
	out := c.redact("GET https://h.test/x?key=AQ.newStyleKey_0123456789\n{\"k\":\"AQ.newStyleKey_0123456789\"}")
	assert.NotContains(t, out, "AQ.newStyleKey_0123456789")
	assert.Contains(t, out, "***")
}
