package distributed_config

// =============================================================================
// ESSENTIAL PROCESS:
// Top-level entrypoint package and alias facade for the distributed-config
// library, exporting constructors, profile factories, and helper utilities.
//
// DATA FLOW:
// 1. Input: Profile names ("standalone", "test", "staging", "production"), YAML nodes, ciphertexts.
// 2. Logic: Delegates initialization to facade.NewConfig and secret/loader packages.
// 3. Output: Initialized *Config facade instance with live configuration hooks.
//
// KEY PARAMETERS:
// - profile: Runtime configuration profile selecting synchronization strategy.
// - targetName: Executable or configuration basename for path resolution.
// =============================================================================

import (
	"github.com/Bastien-Antigravity/distributed-config/src/facade"
	"github.com/Bastien-Antigravity/distributed-config/src/loader"
	"github.com/Bastien-Antigravity/distributed-config/src/network"
	"github.com/Bastien-Antigravity/distributed-config/src/secret"
	"gopkg.in/yaml.v3"
)

// -----------------------------------------------------------------------------

// ErrVersionConflict is returned when an OCC update or delete fails due to a version mismatch.
var ErrVersionConflict = network.ErrVersionConflict

// -----------------------------------------------------------------------------

// Config is the main configuration object returned by the library.
// It wraps the core configuration data and provides access to helper methods.
type Config = facade.Config

// New initializes a new configuration instance based on the specified profile.
//
// Profiles:
//   - "production": Connects to Config Server (GET & PUT), Full Synchronization.
//   - "staging":    Connects to Config Server (GET only), No Updates.
//   - "test":       Uses Local Defaults (127.0.0.2) but mimics Production behavior.
//   - "standalone": Local YAML only, No network connection.
func New(profile string) *Config {
	return facade.NewConfig(profile)
}

// ProcessNode is a helper that expands environment variables in a YAML node.
func ProcessNode(n *yaml.Node) {
	loader.ProcessNode(n)
}

// ResolveConfigPath returns the absolute path to the configuration file based on platform search rules.
func ResolveConfigPath(targetName string) string {
	return loader.ResolveConfigPath(targetName)
}

// Encrypt encrypts plaintext with a volatile RSA public key PEM into ENC(base64).
func Encrypt(plaintext, publicKeyPEM string) (string, error) {
	return secret.EncryptVolatile(plaintext, publicKeyPEM)
}

// Decrypt decrypts a single ENC(...) ciphertext string.
func Decrypt(ciphertext string) (string, error) {
	return secret.Decrypt(ciphertext)
}

// DecryptForService decrypts a single ENC(...) ciphertext using the scoped private key for serviceName.
func DecryptForService(ciphertext, serviceName string) (string, error) {
	return secret.DecryptForService(ciphertext, serviceName)
}

// SetDefaultServiceName registers the default process service identity for scoped key resolution.
func SetDefaultServiceName(name string) {
	secret.SetDefaultServiceName(name)
}

// DecryptWithKey decrypts a single ENC(...) ciphertext using a volatile private key PEM without touching disk or cache.
func DecryptWithKey(ciphertext, privateKeyPEM string) (string, error) {
	return secret.DecryptWithPrivateKeyPEM(ciphertext, privateKeyPEM)
}

// GenerateEphemeralKeyPair generates a volatile RSA keypair in memory without writing to disk.
func GenerateEphemeralKeyPair(bits int) (publicKeyPEM, privateKeyPEM string, err error) {
	return secret.GenerateEphemeralKeyPairPEM(bits)
}

// ProcessConfigSecrets is a helper that decrypts all ENC(...) blocks in a raw byte slice.
func ProcessConfigSecrets(content []byte) ([]byte, error) {
	return secret.ProcessConfigSecrets(content)
}
