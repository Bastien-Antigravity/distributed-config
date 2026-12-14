package loader

// =============================================================================
// ESSENTIAL PROCESS:
// YAML configuration loader, file creator, and regex-based ${VAR:default}
// environment variable expansion engine.
//
// DATA FLOW:
// 1. Input: Filesystem YAML documents and OS environment variables.
// 2. Logic: Parses YAML nodes, applies regex expansion on scalar values, and handles missing files.
// 3. Output: Hydrated and unmarshaled *core.Config structs.
//
// KEY PARAMETERS:
// - envRegex: Regex matching ${VAR} and ${VAR:fallback} interpolation patterns.
// =============================================================================

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	models "github.com/Bastien-Antigravity/distributed-config/src/core"
	"github.com/Bastien-Antigravity/distributed-config/src/secret"

	"gopkg.in/yaml.v3"
)

// -----------------------------------------------------------------------------

// Regex for environment variable expansion: ${VAR} or ${VAR:default}
var envRegex = regexp.MustCompile(`\$\{([^}]+)\}`)

// -----------------------------------------------------------------------------

// LoadConfigFromFile loads the core configuration from disk.
// Fails fast if the file does not exist (never creates static fallback YAML files).
func LoadConfigFromFile(config *models.Config, filePath string) error {
	err := LoadYAML(filePath, config)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("config file not found: %s", filePath)
		}
		return err
	}
	if svcName := strings.TrimSpace(config.Common.Name); svcName != "" {
		secret.SetDefaultServiceName(svcName)
	}
	config.Logger.Info("Config Loaded from File: %s", filePath)
	loadPublicKey(config)
	return nil
}

// -----------------------------------------------------------------------------

// loadPublicKey attempts to find and load the service or fleet public key into Common.PublicKey.
func loadPublicKey(config *models.Config) {
	// 1. Check explicit ENV override
	path := strings.TrimSpace(os.Getenv("BASTIEN_PUBLIC_KEY_PATH"))
	if path == "" {
		// 2. Check per-service scoped public key (<BASTIEN_PUBLIC_KEYS_DIR:-/etc/bastien/pubkeys>/<slug>.pub)
		if svcName := strings.TrimSpace(config.Common.Name); svcName != "" {
			if norm, err := secret.NormalizeServiceName(svcName); err == nil {
				pubDir := strings.TrimSpace(os.Getenv("BASTIEN_PUBLIC_KEYS_DIR"))
				if pubDir == "" {
					pubDir = "/etc/bastien/pubkeys"
				}
				if root, openRootErr := os.OpenRoot(pubDir); openRootErr == nil {
					defer root.Close()
					slug := strings.ReplaceAll(norm, "_", "-")
					for _, ext := range []string{".pub", ".pem"} {
						cand := slug + ext
						file, openErr := root.Open(cand)
						if openErr != nil {
							continue
						}
						info, statErr := file.Stat()
						if statErr != nil || !info.Mode().IsRegular() || info.Size() > (1<<20) {
							_ = file.Close()
							continue
						}
						content, readErr := io.ReadAll(io.LimitReader(file, (1<<20)+1))
						_ = file.Close()
						if readErr == nil && len(content) <= (1<<20) {
							config.Common.PublicKey = strings.TrimSpace(string(content))
							config.Logger.Info("Public Key Loaded from %s", filepath.Join(pubDir, cand))
							return
						}
					}
				}
			}
		}
	}
	candidates := []string{path}
	if path == "" {
		candidates = []string{"/etc/bastien/public.pem", "./public.pem"}
	}
	for _, cand := range candidates {
		content, err := os.ReadFile(cand)
		if err != nil {
			continue
		}
		config.Common.PublicKey = strings.TrimSpace(string(content))
		config.Logger.Info("Public Key Loaded from %s", cand)
		return
	}
}

// -----------------------------------------------------------------------------

// LoadConfigFromFileOptional loads YAML when present, returning (loaded, err) without a separate stat check.
// If the file is missing and CONFIG_PATH is not explicitly set, it returns (false, nil) for server/env discovery.
func LoadConfigFromFileOptional(config *models.Config, filePath string) (bool, error) {
	err := LoadYAML(filePath, config)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if strings.TrimSpace(os.Getenv("CONFIG_PATH")) != "" {
				return false, fmt.Errorf("explicit CONFIG_PATH file not found: %s", filePath)
			}
			config.Logger.Info("Config file missing at '%s'. Proceeding with Environment/Server discovery...", filePath)
			return false, nil
		}
		return false, err
	}
	if svcName := strings.TrimSpace(config.Common.Name); svcName != "" {
		secret.SetDefaultServiceName(svcName)
	}
	loadPublicKey(config)
	return true, nil
}

// LoadConfigFromFileSafe loads the YAML configuration with safety checks.
// Behavior: If the file is missing, it returns nil (no error). It DOES NOT
// generate skeletons. This allows for Environment-First bootstrapping where
// config tags like CF_IP/CF_PORT are provided via ENV variables.
func LoadConfigFromFileSafe(config *models.Config, filePath string) error {
	_, err := LoadConfigFromFileOptional(config, filePath)
	return err
}

// -----------------------------------------------------------------------------

// ProcessNode recursively traverses the YAML node tree.
// It expands env variables and forces all scalars to strings, except for unquoted booleans.
func ProcessNode(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode {
		wasQuoted := n.Style == yaml.DoubleQuotedStyle || n.Style == yaml.SingleQuotedStyle
		// Expand Environment Variables using Regex (more robust than os.Expand for custom syntax)
		if strings.Contains(n.Value, "${") {
			n.Value = envRegex.ReplaceAllStringFunc(n.Value, func(m string) string {
				// Trim the ${ and }
				content := m[2 : len(m)-1]
				parts := strings.SplitN(content, ":", 2)
				val := os.Getenv(parts[0])
				if val == "" && len(parts) > 1 {
					val = strings.TrimPrefix(parts[1], "-")
				}
				return strings.Trim(val, "\"")
			})
		}

		// Force types: Unquoted booleans remain bool, everything else (including quoted "true"/"false") becomes string
		lowerVal := strings.ToLower(n.Value)
		if !wasQuoted && (lowerVal == "true" || lowerVal == "false") {
			n.Tag = "!!bool"
			n.Style = 0 // Plain style for booleans
		} else {
			n.Tag = "!!str"
			n.Style = yaml.DoubleQuotedStyle
		}
	}
	for _, child := range n.Content {
		ProcessNode(child)
	}
}

// -----------------------------------------------------------------------------

// LoadYAML is the generic low-level utility to load and parse any YAML file.
// It applies Environment Variable Expansion (${VAR:default}) and enforces
// consistent string-typing (except for booleans) natively on the node tree.
func LoadYAML(filePath string, target interface{}) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read file '%s': %w", filePath, err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("failed to parse yaml file '%s' into nodes: %w", filePath, err)
	}

	ProcessNode(&root)

	// If target is a Config struct, we perform a Deep Merge to preserve existing capabilities
	if cfg, ok := target.(*models.Config); ok {
		var raw map[string]interface{}
		if err := root.Decode(&raw); err != nil {
			return fmt.Errorf("failed to decode yaml file '%s' into map: %w", filePath, err)
		}

		// Preserve existing capabilities and local sections before root.Decode(cfg),
		// because yaml.Node.Decode mutates non-nil maps in-place and overwrites sub-keys.
		existingCaps := cfg.CapabilitiesSnapshot()
		var existingLocal map[string]interface{}
		if len(cfg.Local) > 0 {
			existingLocal = models.DeepMerge(make(map[string]interface{}), cfg.Local)
			cfg.Local = nil
		}

		// 1. Decode standard sections (Common, Capabilities, Local)
		if err := root.Decode(cfg); err != nil {
			return fmt.Errorf("failed to decode yaml file '%s' into config: %w", filePath, err)
		}

		// 2. Perform Deep Merge on Capabilities so existing sub-keys are preserved and overridden by file keys
		if caps, ok := raw["capabilities"].(map[string]interface{}); ok {
			cfg.ReplaceCapabilities(models.DeepMerge(existingCaps, caps))
		} else if len(existingCaps) > 0 {
			cfg.ReplaceCapabilities(models.DeepMerge(existingCaps, cfg.CapabilitiesSnapshot()))
		} else if !cfg.HasCapabilities() {
			cfg.ReplaceCapabilities(make(map[string]interface{}))
		}

		// 3. Perform Deep Merge on Local so existing sub-keys are preserved and overridden by file keys
		if localMap, ok := raw["local"].(map[string]interface{}); ok {
			cfg.Local = models.DeepMerge(existingLocal, localMap)
		} else if len(existingLocal) > 0 {
			cfg.Local = models.DeepMerge(existingLocal, cfg.Local)
		}
		if cfg.Local == nil {
			cfg.Local = make(map[string]interface{})
		}
	} else {
		if err := root.Decode(target); err != nil {
			return fmt.Errorf("failed to decode yaml file '%s': %w", filePath, err)
		}
	}

	return nil
}
