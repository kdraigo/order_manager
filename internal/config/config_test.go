package config

import (
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), mode))
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	_, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	write(t, filepath.Join(dir, "kdraigo.key"), "key_id: k-1\nprivate_key: "+hex.EncodeToString(priv)+"\n", 0o600)
	write(t, filepath.Join(dir, "manager.yaml"), "name: bots-1\nstate_dir: state\norders: orders.yaml\nkdraigo:\n  key_file: kdraigo.key\n", 0o644)

	c, err := Load(filepath.Join(dir, "manager.yaml"))
	require.NoError(t, err)
	assert.Empty(t, c.Problems())
	assert.Equal(t, filepath.Join(dir, "state"), c.StateDir, "relative to the file")
	assert.Equal(t, filepath.Join(dir, "orders.yaml"), c.Orders)
	assert.Equal(t, DefaultEndpoint, c.Kdraigo.Endpoint)
	assert.Equal(t, DefaultTelemetryURL, c.Kdraigo.TelemetryURL)
	k, err := c.KdraigoKey()
	require.NoError(t, err)
	assert.Equal(t, "k-1", k.KeyID)
}

func TestProblems(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "manager.yaml"), "kdraigo:\n  key_file: kdraigo.key\n", 0o644)
	c, err := Load(filepath.Join(dir, "manager.yaml"))
	require.NoError(t, err)
	probs := strings.Join(c.Problems(), "\n")
	for _, want := range []string{"name is not set", "state_dir is not set", "orders is not set", "kdraigo.key does not exist"} {
		assert.Contains(t, probs, want)
	}

	write(t, filepath.Join(dir, "kdraigo.key"), "key_id: k\nprivate_key: abc\n", 0o644)
	assert.Contains(t, strings.Join(c.Problems(), "\n"), "can be read by other users (mode 644)")
	_, err = c.KdraigoKey()
	assert.ErrorContains(t, err, "chmod 600")

	require.NoError(t, os.Chmod(filepath.Join(dir, "kdraigo.key"), 0o600))
	_, err = c.KdraigoKey()
	assert.ErrorContains(t, err, "not a hex Ed25519 private key")
	write(t, filepath.Join(dir, "kdraigo.key"), "key_id: k\n", 0o600)
	_, err = c.KdraigoKey()
	assert.ErrorContains(t, err, "key_id and private_key are both needed")

	c.Name = strings.Repeat("x", 61)
	assert.Contains(t, strings.Join(c.Problems(), "\n"), "at most 60 bytes")
}
