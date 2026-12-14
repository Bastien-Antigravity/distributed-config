package secret

// =============================================================================
// ESSENTIAL PROCESS:
// Cryptographic subsystem handling RSA-OAEP secret encryption and decryption,
// supporting inline ENC(...) token extraction across configurations.
//
// DATA FLOW:
// 1. Input: Plaintext secrets, PEM keys, or ENC(...) ciphertext strings/byte buffers.
// 2. Logic: Uses RSA-2048 with SHA-256 OAEP padding; resolves private key from env or disk.
// 3. Output: Decrypted plaintext strings or parsed configuration payloads.
//
// KEY PARAMETERS:
// - BASTIEN_PRIVATE_KEY: Raw PEM string environment override.
// - BASTIEN_PRIVATE_KEY_PATH: Explicit filesystem path to private key PEM.
// - BASTIEN_KEYS_DIR: Directory holding per-service <service>.pem keys (default: /etc/bastien/keys).
// =============================================================================

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// -----------------------------------------------------------------------------

// ENC_REGEX matches ENC(base64_blob)
var ENC_REGEX = regexp.MustCompile(`ENC\(([^)]+)\)`)

var validServiceNameRegex = regexp.MustCompile(`^[a-z0-9]+(?:[-_][a-z0-9]+)*$`)

const maxScopedKeySize int64 = 1 << 20 // 1 MiB safety limit for PEM key files

var defaultSystemPrivateKeyPath = "/etc/bastien/private.pem"
var defaultKeysDir = "/etc/bastien/keys"

type cachedScopedKey struct {
	key     *rsa.PrivateKey
	modTime time.Time
	size    int64
}

var (
	keyCacheMu         sync.RWMutex
	cachedKey          *rsa.PrivateKey
	cachedEnvHash      [32]byte
	cachedPath         string
	cachedModTime      time.Time
	cachedSize         int64
	defaultServiceName string
	scopedKeyCache     = make(map[string]cachedScopedKey)
)

// -----------------------------------------------------------------------------

// ResetKeyCache clears all in-memory memoized RSA private keys and default service identity.
func ResetKeyCache() {
	keyCacheMu.Lock()
	defer keyCacheMu.Unlock()
	cachedKey = nil
	cachedEnvHash = [32]byte{}
	cachedPath = ""
	cachedModTime = time.Time{}
	cachedSize = 0
	defaultServiceName = ""
	scopedKeyCache = make(map[string]cachedScopedKey)
}

// -----------------------------------------------------------------------------

// SetDefaultServiceName registers the current process service identity for scoped <service>.pem lookup.
func SetDefaultServiceName(name string) {
	keyCacheMu.Lock()
	defaultServiceName = strings.TrimSpace(name)
	keyCacheMu.Unlock()
}

// -----------------------------------------------------------------------------

// GetDefaultServiceName returns the registered default service identity for scoped key lookup.
func GetDefaultServiceName() string {
	keyCacheMu.RLock()
	name := defaultServiceName
	keyCacheMu.RUnlock()
	return name
}

// -----------------------------------------------------------------------------

func parsePrivateKeyPEM(data []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil || (block.Type != "RSA PRIVATE KEY" && block.Type != "PRIVATE KEY") {
		return nil, fmt.Errorf("failed to decode PEM block containing RSA private key")
	}

	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse private key: %w", err)
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not an RSA private key")
	}
	return rsaKey, nil
}

// -----------------------------------------------------------------------------

// NormalizeServiceName validates and normalizes a service identity slug for root-confined key lookup.
func NormalizeServiceName(name string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(name))
	if !validServiceNameRegex.MatchString(norm) {
		return "", fmt.Errorf("invalid service identity: %q", name)
	}
	return norm, nil
}

// -----------------------------------------------------------------------------

func scopedKeyCandidates(normName string) []string {
	hyphenSlug := strings.ReplaceAll(normName, "_", "-")
	underSlug := strings.ReplaceAll(normName, "-", "_")
	candidates := []string{hyphenSlug + ".pem"}
	if underSlug != hyphenSlug {
		candidates = append(candidates, underSlug+".pem")
	}
	// Explicit trusted alias for legacy log-shipper identity sharing watchdog-agent key.
	if hyphenSlug == "log-shipper" {
		candidates = append(candidates, "watchdog-agent.pem", "watchdog_agent.pem")
	}
	return candidates
}

// -----------------------------------------------------------------------------

func loadScopedKeyFromDir(keysDir, serviceName string) (*rsa.PrivateKey, error) {
	norm, err := NormalizeServiceName(serviceName)
	if err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(keysDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("open scoped key directory %s: %w", keysDir, err)
	}
	defer root.Close()

	for _, candidate := range scopedKeyCandidates(norm) {
		file, openErr := root.Open(candidate)
		if errors.Is(openErr, os.ErrNotExist) {
			continue
		}
		if openErr != nil {
			return nil, fmt.Errorf("scoped private key %s rejected: %w", candidate, openErr)
		}

		info, statErr := file.Stat()
		if statErr != nil {
			_ = file.Close()
			return nil, fmt.Errorf("stat scoped private key %s: %w", candidate, statErr)
		}
		if !info.Mode().IsRegular() {
			_ = file.Close()
			return nil, fmt.Errorf("scoped private key %s must be a regular file", candidate)
		}
		if info.Size() > maxScopedKeySize {
			_ = file.Close()
			return nil, fmt.Errorf("scoped private key %s exceeds size limit (%d bytes)", candidate, maxScopedKeySize)
		}

		cacheKey := filepath.Join(keysDir, candidate)
		keyCacheMu.RLock()
		if entry, ok := scopedKeyCache[cacheKey]; ok && entry.key != nil && entry.modTime.Equal(info.ModTime()) && entry.size == info.Size() {
			k := entry.key
			keyCacheMu.RUnlock()
			_ = file.Close()
			return k, nil
		}
		keyCacheMu.RUnlock()

		data, readErr := io.ReadAll(io.LimitReader(file, maxScopedKeySize+1))
		_ = file.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read scoped private key %s: %w", candidate, readErr)
		}
		if int64(len(data)) > maxScopedKeySize {
			return nil, fmt.Errorf("scoped private key %s exceeds size limit (%d bytes)", candidate, maxScopedKeySize)
		}

		rsaKey, parseErr := parsePrivateKeyPEM(data)
		if parseErr != nil {
			return nil, parseErr
		}

		keyCacheMu.Lock()
		if scopedKeyCache == nil {
			scopedKeyCache = make(map[string]cachedScopedKey)
		}
		scopedKeyCache[cacheKey] = cachedScopedKey{
			key:     rsaKey,
			modTime: info.ModTime(),
			size:    info.Size(),
		}
		keyCacheMu.Unlock()

		return rsaKey, nil
	}

	return nil, os.ErrNotExist
}

// -----------------------------------------------------------------------------

func getPrivateKeyForService(serviceName string) (*rsa.PrivateKey, error) {
	// 1. Check for direct key content in environment variable (Highest Priority)
	keyContent := os.Getenv("BASTIEN_PRIVATE_KEY")
	if keyContent != "" {
		envHash := sha256.Sum256([]byte(keyContent))
		keyCacheMu.RLock()
		if cachedKey != nil && cachedPath == "" && cachedEnvHash == envHash {
			k := cachedKey
			keyCacheMu.RUnlock()
			return k, nil
		}
		keyCacheMu.RUnlock()

		rsaKey, err := parsePrivateKeyPEM([]byte(keyContent))
		if err != nil {
			return nil, err
		}

		keyCacheMu.Lock()
		cachedKey = rsaKey
		cachedEnvHash = envHash
		cachedPath = ""
		cachedModTime = time.Time{}
		cachedSize = 0
		keyCacheMu.Unlock()
		return rsaKey, nil
	}

	// 2. Explicit file path override via environment variable
	keyPath := strings.TrimSpace(os.Getenv("BASTIEN_PRIVATE_KEY_PATH"))
	if keyPath == "" {
		// 3. Per-service scoped private key (<BASTIEN_KEYS_DIR>/<service>.pem)
		effectiveService := strings.TrimSpace(serviceName)
		if effectiveService == "" {
			effectiveService = strings.TrimSpace(os.Getenv("BASTIEN_SERVICE_NAME"))
		}
		if effectiveService == "" {
			effectiveService = GetDefaultServiceName()
		}
		if effectiveService != "" {
			keysDir := strings.TrimSpace(os.Getenv("BASTIEN_KEYS_DIR"))
			if keysDir == "" {
				keysDir = defaultKeysDir
			}
			rsaKey, scopedErr := loadScopedKeyFromDir(keysDir, effectiveService)
			if scopedErr == nil {
				return rsaKey, nil
			}
			if !errors.Is(scopedErr, os.ErrNotExist) {
				return nil, scopedErr
			}
		}

		// 4. Legacy fallback path (/etc/bastien/private.pem -> ./private.pem outside production)
		keyPath = defaultSystemPrivateKeyPath
		if _, err := os.Stat(keyPath); os.IsNotExist(err) && os.Getenv("APP_ENV") != "production" {
			// Local sandbox fallback only when system key does not exist outside production
			if _, localErr := os.Stat("./private.pem"); localErr == nil {
				keyPath = "./private.pem"
			}
		}
	}

	info, err := os.Stat(keyPath)
	if err != nil {
		return nil, fmt.Errorf("private key not found in BASTIEN_PRIVATE_KEY or at %s: %w", keyPath, err)
	}

	keyCacheMu.RLock()
	if cachedKey != nil && cachedPath == keyPath && cachedModTime.Equal(info.ModTime()) && cachedSize == info.Size() {
		k := cachedKey
		keyCacheMu.RUnlock()
		return k, nil
	}
	keyCacheMu.RUnlock()

	data, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("private key not found in BASTIEN_PRIVATE_KEY or at %s: %w", keyPath, err)
	}

	rsaKey, err := parsePrivateKeyPEM(data)
	if err != nil {
		return nil, err
	}

	keyCacheMu.Lock()
	cachedKey = rsaKey
	cachedEnvHash = [32]byte{}
	cachedPath = keyPath
	cachedModTime = info.ModTime()
	cachedSize = info.Size()
	keyCacheMu.Unlock()

	return rsaKey, nil
}

// -----------------------------------------------------------------------------

// Encrypt encrypts the plaintext using the provided RSA Public Key (PEM format).
// Returns ENC(base64(ciphertext))
func Encrypt(plaintext, publicKeyPEM string) (string, error) {
	return EncryptVolatile(plaintext, publicKeyPEM)
}

// -----------------------------------------------------------------------------

// Decrypt decrypts the ciphertext using the resolved RSA Private Key.
// It expects the format ENC(base64_ciphertext).
func Decrypt(ciphertext string) (string, error) {
	return DecryptForService(ciphertext, "")
}

// -----------------------------------------------------------------------------

// DecryptForService decrypts an ENC(...) ciphertext using the scoped private key
// for serviceName (or configured env/legacy fallback when no scoped key exists).
func DecryptForService(ciphertext, serviceName string) (string, error) {
	priv, err := getPrivateKeyForService(serviceName)
	if err != nil {
		return "", err
	}
	return decryptWithKey(ciphertext, priv)
}

// -----------------------------------------------------------------------------

func decryptWithKey(ciphertext string, priv *rsa.PrivateKey) (string, error) {
	if !strings.HasPrefix(ciphertext, "ENC(") || !strings.HasSuffix(ciphertext, ")") {
		return "", fmt.Errorf("invalid ciphertext format")
	}

	rawB64 := ciphertext[4 : len(ciphertext)-1]
	data, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil {
		return "", err
	}

	plaintext, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, data, nil)
	if err != nil {
		return "", err
	}

	return string(plaintext), nil
}

// -----------------------------------------------------------------------------

// ProcessConfigSecrets takes the raw YAML content, finds all "ENC(...)" strings,
// decrypts them using the RSA Private Key, and returns the modified content.
// Fails fast if any ENC(...) token is present and the key is missing or decryption fails.
func ProcessConfigSecrets(content []byte) ([]byte, error) {
	return ProcessConfigSecretsForService(content, "")
}

// -----------------------------------------------------------------------------

// ProcessConfigSecretsForService decrypts all ENC(...) blocks in content using the
// scoped private key for serviceName (failing fast on missing key or mismatch).
func ProcessConfigSecretsForService(content []byte, serviceName string) ([]byte, error) {
	if !ENC_REGEX.Match(content) {
		return content, nil
	}

	priv, err := getPrivateKeyForService(serviceName)
	if err != nil {
		return nil, fmt.Errorf("secret decryption failed: %w", err)
	}

	var decryptErr error
	result := ENC_REGEX.ReplaceAllFunc(content, func(match []byte) []byte {
		if decryptErr != nil {
			return match
		}
		decrypted, err := decryptWithKey(string(match), priv)
		if err != nil {
			decryptErr = fmt.Errorf("failed to decrypt secret token: %w", err)
			return match
		}
		return []byte(decrypted)
	})
	if decryptErr != nil {
		return nil, decryptErr
	}

	return result, nil
}
