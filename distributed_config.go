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
	"github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/facade"
	"github.com/Bastien-Antigravity/distributed-config/src/loader"
	"github.com/Bastien-Antigravity/distributed-config/src/network"
	"github.com/Bastien-Antigravity/distributed-config/src/secret"
	"github.com/Bastien-Antigravity/distributed-config/src/utils"

	"gopkg.in/yaml.v3"
)

// -----------------------------------------------------------------------------

// Logger is the canonical 11-level non-owning Printf-style logger interface.
type Logger = utils.Logger

// NoOpLogger is a zero-allocation Logger discarding all log calls.
type NoOpLogger = utils.NoOpLogger

// EnsureSafeLogger returns l if non-nil or the shared zero-alloc NoOpLogger singleton.
func EnsureSafeLogger(l Logger) Logger {
	return utils.EnsureSafeLogger(l)
}

// -----------------------------------------------------------------------------

// WriteOutcome classifies the result of a configuration mutation request.
type WriteOutcome = core.WriteOutcome

const (
	WriteRejected  = core.WriteRejected
	WriteCommitted = core.WriteCommitted
	WriteLocalOnly = core.WriteLocalOnly
)

var (
	// ErrVersionConflict is returned when an OCC update or delete fails due to a version mismatch.
	ErrVersionConflict = network.ErrVersionConflict
	// ErrConfigServerOffline is returned when a distributed write cannot reach config-server.
	ErrConfigServerOffline = core.ErrConfigServerOffline
	// ErrStaleSnapshot is returned when a received full snapshot is older than the current revision.
	ErrStaleSnapshot = core.ErrStaleSnapshot
)

// -----------------------------------------------------------------------------

// Config is the main configuration object returned by the library.
// It wraps the core configuration data and provides access to helper methods.
type Config = facade.Config

// NewE initializes a new configuration instance based on profile and returns cold-path errors explicitly.
func NewE(profile string) (*Config, error) {
	return facade.NewConfigE(profile)
}

// NewEWithLogger initializes a new configuration instance with an explicit non-owning Logger
// active from cold startup and propagated to underlying safe-socket transports.
func NewEWithLogger(profile string, logger Logger) (*Config, error) {
	return facade.NewConfigEWithLogger(profile, logger)
}

// New initializes a new configuration instance based on the specified profile.
// Deprecated: prefer NewE so cold-path initialization errors are never swallowed.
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
