package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestLoadGeneratedEncryptionKeyPersistsAcrossReloads(t *testing.T) {
	resetViperWithJWTSecret(t)
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("TOTP_ENCRYPTION_KEY", "")
	first, err := Load()
	require.NoError(t, err)
	require.Len(t, first.Totp.EncryptionKey, 64)
	require.False(t, first.Totp.EncryptionKeyConfigured)

	// Simulate a fresh process: viper must not retain the first generated key.
	viper.Reset()
	second, err := LoadForBootstrap()
	require.NoError(t, err)
	require.Equal(t, first.Totp.EncryptionKey, second.Totp.EncryptionKey)
	require.False(t, second.Totp.EncryptionKeyConfigured)
	stored, err := os.ReadFile(filepath.Join(dataDir, generatedEncryptionKeyFile))
	require.NoError(t, err)
	require.Equal(t, first.Totp.EncryptionKey, strings.TrimSpace(string(stored)))
}

func TestLoadExplicitEncryptionKeyTakesPriority(t *testing.T) {
	resetViperWithJWTSecret(t)
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	path := filepath.Join(dataDir, generatedEncryptionKeyFile)
	generated, err := loadOrCreateEncryptionKey(path)
	require.NoError(t, err)
	explicit := strings.Repeat("ab", 32)
	t.Setenv("TOTP_ENCRYPTION_KEY", explicit)
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, explicit, cfg.Totp.EncryptionKey)
	require.True(t, cfg.Totp.EncryptionKeyConfigured)
	stored, err := readEncryptionKey(path)
	require.NoError(t, err)
	require.Equal(t, generated, stored)
}

func TestLoadOrCreateEncryptionKeyConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", generatedEncryptionKeyFile)
	const workers = 16
	keys := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keys[i], errs[i] = loadOrCreateEncryptionKey(path)
		}()
	}
	wg.Wait()
	for i := range keys {
		require.NoError(t, errs[i])
		require.Len(t, keys[i], 64)
		require.Equal(t, keys[0], keys[i])
	}
}

func TestLoadOrCreateEncryptionKeyDoesNotReplaceDamagedFile(t *testing.T) {
	for _, content := range []string{"", "not-a-hex-key", strings.Repeat("a", 62)} {
		t.Run(content, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), generatedEncryptionKeyFile)
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			_, err := loadOrCreateEncryptionKey(path)
			require.Error(t, err)
			stored, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, content, string(stored))
		})
	}
}

func TestGeneratedEncryptionKeyPath(t *testing.T) {
	dataDir := t.TempDir()
	configFile := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("DATA_DIR", dataDir)
	require.Equal(t, filepath.Join(dataDir, generatedEncryptionKeyFile), generatedEncryptionKeyPath(configFile))
	t.Setenv("DATA_DIR", "")
	require.Equal(t, filepath.Join(filepath.Dir(configFile), generatedEncryptionKeyFile), generatedEncryptionKeyPath(configFile))
}
