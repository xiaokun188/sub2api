package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const generatedEncryptionKeyFile = ".totp_encryption_key"

// Keep the fallback key with the persistent data/configuration, never in the
// database alongside the secrets it encrypts. Explicit keys always take priority.
func generatedEncryptionKeyPath(configFile string) string {
	if dataDir := strings.TrimSpace(os.Getenv("DATA_DIR")); dataDir != "" {
		return filepath.Join(dataDir, generatedEncryptionKeyFile)
	}
	if configFile != "" {
		return filepath.Join(filepath.Dir(configFile), generatedEncryptionKeyFile)
	}
	if info, err := os.Stat("/app/data"); err == nil && info.IsDir() {
		return filepath.Join("/app/data", generatedEncryptionKeyFile)
	}
	return filepath.Join("data", generatedEncryptionKeyFile)
}

func readEncryptionKey(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(data))
	decoded, err := hex.DecodeString(key)
	if err != nil || len(decoded) != 32 {
		return "", fmt.Errorf("encryption key file %q must contain 64 hexadecimal characters", path)
	}
	return key, nil
}

func loadOrCreateEncryptionKey(path string) (string, error) {
	key, err := readEncryptionKey(path)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		// Never replace an unreadable or damaged key: existing ciphertext may
		// still depend on it and needs administrator recovery.
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("create encryption key directory: %w", err)
	}
	key, err = generateJWTSecret(32)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".totp-encryption-key-*")
	if err != nil {
		return "", fmt.Errorf("create encryption key file: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(key + "\n"); err != nil {
		return "", fmt.Errorf("write encryption key file: %w", err)
	}
	if err := file.Sync(); err != nil {
		return "", fmt.Errorf("sync encryption key file: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("close encryption key file: %w", err)
	}
	// Publish the complete file without replacing a key another process may
	// have created. All instances sharing this directory read the same key.
	if err := os.Link(file.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return readEncryptionKey(path)
		}
		return "", fmt.Errorf("persist encryption key file: %w", err)
	}
	return key, nil
}
