package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GENGOYA_HOME", dir)

	in := &Config{
		DefaultProvider: "openai",
		DefaultModel:    "gpt-image-2",
		Providers: map[string]ProviderKeys{
			"openai": {APIKey: "sk-test-openai"},
			"gemini": {APIKey: "AIza-test-gemini"},
		},
	}
	require.NoError(t, Save(in, "test"))

	path := filepath.Join(dir, "test", "config.yaml")
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())

	out, err := Load("test")
	require.NoError(t, err)
	assert.Equal(t, "openai", out.DefaultProvider)
	assert.Equal(t, "gpt-image-2", out.DefaultModel)
	assert.Equal(t, "sk-test-openai", out.Providers["openai"].APIKey)
	assert.Equal(t, "AIza-test-gemini", out.Providers["gemini"].APIKey)
}

func TestLoadMissing(t *testing.T) {
	t.Setenv("GENGOYA_HOME", t.TempDir())
	_, err := Load("missing")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "config init")
}

func TestAPIKeyEnvFallback(t *testing.T) {
	t.Setenv("GENGOYA_HOME", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "sk-from-env")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "google-key")

	cfg := &Config{
		DefaultProvider: "openai",
		Providers:       map[string]ProviderKeys{},
	}
	assert.Equal(t, "sk-from-env", cfg.APIKey("openai"))
	assert.Equal(t, "google-key", cfg.APIKey("gemini"))

	cfg.Providers["openai"] = ProviderKeys{APIKey: "sk-from-file"}
	assert.Equal(t, "sk-from-file", cfg.APIKey("openai"))
}

func TestRunwayAPIKey(t *testing.T) {
	t.Setenv("RUNWAYML_API_SECRET", "key_from_env")
	cfg := &Config{DefaultProvider: "gemini", Providers: map[string]ProviderKeys{}}
	assert.Equal(t, "key_from_env", cfg.APIKey("runway"))

	cfg.Providers["runway"] = ProviderKeys{APIKey: "key_from_file"}
	assert.Equal(t, "key_from_file", cfg.APIKey("runway"), "config file wins over env")

	t.Setenv("RUNWAYML_API_SECRET", "")
	assert.Equal(t, "", (&Config{}).APIKey("runway"))
	assert.Equal(t, "", (&Config{}).APIKey("nope"))
}

func TestValidate(t *testing.T) {
	assert.Error(t, (&Config{}).Validate())
	assert.NoError(t, (&Config{DefaultProvider: "openai"}).Validate())
}

func TestProfileDir(t *testing.T) {
	base := t.TempDir()
	t.Setenv("GENGOYA_HOME", base)

	dir, err := ProfileDir("alice")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(base, "alice"), dir)

	root, err := ProfileDir("")
	require.NoError(t, err)
	assert.Equal(t, base, root)
}

func TestSaveTightensExistingModes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GENGOYA_HOME", dir)
	prof := filepath.Join(dir, "loose")
	require.NoError(t, os.MkdirAll(prof, 0o755))
	require.NoError(t, os.Chmod(prof, 0o755))
	path := filepath.Join(prof, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("default_provider: openai\n"), 0o644))
	require.NoError(t, os.Chmod(path, 0o644))

	require.NoError(t, Save(&Config{DefaultProvider: "gemini"}, "loose"))

	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	di, err := os.Stat(prof)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), di.Mode().Perm())
}

func TestLoadWarnsOnReadableConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes")
	}
	dir := t.TempDir()
	t.Setenv("GENGOYA_HOME", dir)
	require.NoError(t, Save(&Config{DefaultProvider: "openai"}, "p"))
	path := filepath.Join(dir, "p", "config.yaml")

	var buf bytes.Buffer
	old := Warn
	Warn = &buf
	t.Cleanup(func() { Warn = old })

	_, err := Load("p")
	require.NoError(t, err)
	assert.Empty(t, buf.String())

	require.NoError(t, os.Chmod(path, 0o644))
	_, err = Load("p")
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "chmod 600")
}

func TestProfileNameStaysInHome(t *testing.T) {
	t.Setenv("GENGOYA_HOME", t.TempDir())
	for _, bad := range []string{"..", ".", "../x", "a/b", `a\b`, "/abs"} {
		_, err := ProfileDir(bad)
		assert.Error(t, err, bad)
		assert.Error(t, Save(&Config{DefaultProvider: "openai"}, bad), bad)
	}
	_, err := ProfileDir("work")
	assert.NoError(t, err)
}
