package core

// =============================================================================
// ESSENTIAL PROCESS:
// Provides typed capability merging, mandatory service validation, and TCP/gRPC/REST
// endpoint address resolution over static YAML capabilities and atomic LiveConfig.
//
// DATA FLOW:
// 1. Input: Capability name, host/port key pairs, and optional destination struct.
// 2. Logic: Merges static Capabilities with dotted and direct LiveConfig overrides.
// 3. Output: Detached capability maps, unmarshaled structs, or formatted host:port strings.
//
// KEY PARAMETERS:
// - capability: Registered ecosystem capability identifier (e.g. 'config_server', 'log_server').
// - hostKey / portKey: Capability field names resolved verbatim without IP rewriting.
// =============================================================================

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
)

// -----------------------------------------------------------------------------

// ResolveCapability returns a detached, merged map for the requested capability,
// combining static Capabilities with direct and dotted LiveConfig overrides.
// Precedence: dotted LiveConfig ("capabilities.<cap>.<k>") > direct LiveConfig ("<cap>.<k>") > static YAML.
func (c *Config) ResolveCapability(key string) (map[string]interface{}, error) {
	mergedMap := make(map[string]interface{})

	caps := c.capabilitiesReadOnly()
	if caps != nil {
		if val, ok := caps[key]; ok && val != nil {
			switch capMap := val.(type) {
			case map[string]interface{}:
				for k, v := range capMap {
					mergedMap[k] = cloneValue(v)
				}
			case map[string]string:
				for k, v := range capMap {
					mergedMap[k] = v
				}
			}
		}
	}

	live := c.currentSections()
	if live != nil {
		if overrides, ok := live[key]; ok {
			for k, v := range overrides {
				switch mergedMap[k].(type) {
				case map[string]interface{}, map[string]string, []interface{}, []string:
					continue
				}
				mergedMap[k] = v
			}
		}
		if capsSection, ok := live["capabilities"]; ok {
			prefix := key + "."
			for k, v := range capsSection {
				if strings.HasPrefix(k, prefix) {
					subKey := strings.TrimPrefix(k, prefix)
					mergedMap[subKey] = v
				}
			}
		}
	}

	if len(mergedMap) == 0 {
		return nil, fmt.Errorf("capability '%s' is strictly required but missing from all sources", key)
	}

	// Ensure scalar identifiers and ports are represented as strings
	for _, portKey := range []string{"port", "grpc_port", "rest_port", "chat_id", "telegram_id"} {
		if v, exists := mergedMap[portKey]; exists {
			if _, isStr := v.(string); !isStr {
				mergedMap[portKey] = fmt.Sprintf("%v", v)
			}
		}
	}

	// For peer capability lookups, promote concrete advertise_* endpoints over bind/wildcard IPs.
	if strings.TrimSpace(c.Common.Name) != "" && !c.isOwnCapability(key) {
		if advIP, ok := mergedMap["advertise_ip"].(string); ok && isConcreteHost(advIP) {
			trimmedAdvIP := strings.TrimSpace(advIP)
			mergedMap["ip"] = trimmedAdvIP
			for _, subHostKey := range []string{"grpc_ip", "rest_ip"} {
				if existing, exists := mergedMap[subHostKey].(string); exists && IsWildcardBindIP(existing) {
					mergedMap[subHostKey] = trimmedAdvIP
				}
			}
		}
		if advGRPC, ok := mergedMap["advertise_grpc_ip"].(string); ok && isConcreteHost(advGRPC) {
			mergedMap["grpc_ip"] = strings.TrimSpace(advGRPC)
		}
		if advREST, ok := mergedMap["advertise_rest_ip"].(string); ok && isConcreteHost(advREST) {
			mergedMap["rest_ip"] = strings.TrimSpace(advREST)
		}
	}

	return mergedMap, nil
}

// -----------------------------------------------------------------------------

// GetCapability extracts a specific capability dictionary and unmarshals it into the target struct.
func (c *Config) GetCapability(key string, target interface{}) error {
	if caps := c.capabilitiesReadOnly(); caps != nil {
		if val, ok := caps[key]; ok && val != nil {
			switch val.(type) {
			case map[string]interface{}, map[string]string:
			default:
				data, err := json.Marshal(val)
				if err != nil {
					return err
				}
				return json.Unmarshal(data, target)
			}
		}
	}

	mergedMap, err := c.ResolveCapability(key)
	if err != nil {
		return err
	}

	data, err := json.Marshal(mergedMap)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

// -----------------------------------------------------------------------------

// ValidateMandatoryServices checks the current configuration against the defined strict service schemas.
// It fails if any ecosystem-standard service (Log, Config, etc.) is missing mandatory parameters.
func (c *Config) ValidateMandatoryServices() error {
	var ls LogServerCap
	if err := c.GetCapability("log_server", &ls); err != nil {
		return err
	}
	if err := ls.Validate(); err != nil {
		return err
	}

	var cs ConfigServerCap
	if err := c.GetCapability("config_server", &cs); err != nil {
		return err
	}
	if err := cs.Validate(); err != nil {
		return err
	}

	return nil
}

// -----------------------------------------------------------------------------

// GetAddress returns the address (host:port) for a given capability.
// It looks for "ip" and "port" keys in the capability configuration.
func (c *Config) GetAddress(capability string) (string, error) {
	return c.getAddr(capability, "ip", "port")
}

// -----------------------------------------------------------------------------

// GetGRPCAddress returns the gRPC address for a given capability.
// Requires explicit 'grpc_port' (and 'grpc_ip' falling back to 'ip').
func (c *Config) GetGRPCAddress(capability string) (string, error) {
	return c.getAddr(capability, "grpc_ip", "grpc_port")
}

// -----------------------------------------------------------------------------

// GetRESTAddress returns the REST management address for a given capability.
// Requires explicit 'rest_port' (and 'rest_ip' falling back to 'ip').
func (c *Config) GetRESTAddress(capability string) (string, error) {
	return c.getAddr(capability, "rest_ip", "rest_port")
}

// -----------------------------------------------------------------------------

// IsWildcardBindIP reports whether ip represents an unspecified wildcard bind address (0.0.0.0, ::, or [::]).
func IsWildcardBindIP(ip string) bool {
	trimmed := strings.Trim(strings.TrimSpace(ip), "[]")
	return trimmed == "0.0.0.0" || trimmed == "::"
}

// -----------------------------------------------------------------------------

func normalizeCapIdentifier(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", "_")
}

// -----------------------------------------------------------------------------

func isConcreteHost(v string) bool {
	trimmed := strings.TrimSpace(v)
	return trimmed != "" && !strings.Contains(trimmed, "${")
}

// -----------------------------------------------------------------------------

func (c *Config) isOwnCapability(capability string) bool {
	normSvc := normalizeCapIdentifier(c.Common.Name)
	normCap := normalizeCapIdentifier(capability)
	if normSvc == "" || normCap == "" {
		return false
	}
	return normSvc == normCap || (normSvc == "log_shipper" && normCap == "watchdog_agent")
}

// -----------------------------------------------------------------------------

func (c *Config) getStaticCapabilityField(capability, key string) string {
	caps := c.capabilitiesReadOnly()
	if caps == nil {
		return ""
	}
	capRaw, ok := caps[capability]
	if !ok {
		return ""
	}
	switch capMap := capRaw.(type) {
	case map[string]interface{}:
		if capMap[key] != nil {
			if s, ok := capMap[key].(string); ok {
				return s
			}
			return fmt.Sprintf("%v", capMap[key])
		}
	case map[string]string:
		if s, exists := capMap[key]; exists {
			return s
		}
	}
	return ""
}

// -----------------------------------------------------------------------------

func (c *Config) getCapabilityField(capability, key string) string {
	if v := c.Get(capability, key); v != "" {
		return v
	}
	if v := c.Get("capabilities", capability+"."+key); v != "" {
		return v
	}
	return c.getStaticCapabilityField(capability, key)
}

// -----------------------------------------------------------------------------

func (c *Config) getListenHostField(capability, key string) string {
	if staticVal := c.getStaticCapabilityField(capability, key); IsWildcardBindIP(staticVal) {
		return strings.TrimSpace(staticVal)
	}
	return c.getCapabilityField(capability, key)
}

// -----------------------------------------------------------------------------

func (c *Config) getAddr(capability, hostKey, portKey string) (string, error) {
	caps := c.capabilitiesReadOnly()
	_, hasStatic := caps[capability]
	hasLivePort := c.getCapabilityField(capability, portKey) != ""
	hasLiveHost := c.getCapabilityField(capability, hostKey) != "" ||
		c.getCapabilityField(capability, "ip") != "" ||
		c.getCapabilityField(capability, "bind_"+hostKey) != "" ||
		c.getCapabilityField(capability, "bind_ip") != "" ||
		c.getCapabilityField(capability, "advertise_"+hostKey) != "" ||
		c.getCapabilityField(capability, "advertise_ip") != ""

	if !hasStatic && !hasLivePort && !hasLiveHost {
		if caps == nil {
			return "", fmt.Errorf("no capabilities found and no live override for %s", capability)
		}
		return "", fmt.Errorf("capability %s not found", capability)
	}

	var host string
	if c.isOwnCapability(capability) {
		if bindVal := c.getListenHostField(capability, "bind_"+hostKey); isConcreteHost(bindVal) {
			host = strings.TrimSpace(bindVal)
		} else if hostKey != "ip" && !isConcreteHost(c.getCapabilityField(capability, hostKey)) {
			if bindIP := c.getListenHostField(capability, "bind_ip"); isConcreteHost(bindIP) {
				host = strings.TrimSpace(bindIP)
			}
		}
	} else {
		if advVal := c.getCapabilityField(capability, "advertise_"+hostKey); isConcreteHost(advVal) {
			host = strings.TrimSpace(advVal)
		} else if hostKey == "ip" {
			if advIP := c.getCapabilityField(capability, "advertise_ip"); isConcreteHost(advIP) {
				host = strings.TrimSpace(advIP)
			}
		} else {
			directHost := c.getCapabilityField(capability, hostKey)
			if !isConcreteHost(directHost) || IsWildcardBindIP(directHost) {
				if advIP := c.getCapabilityField(capability, "advertise_ip"); isConcreteHost(advIP) {
					host = strings.TrimSpace(advIP)
				}
			}
		}
	}

	if host == "" {
		host = c.getListenHostField(capability, hostKey)
		if hostKey != "ip" && c.getStaticCapabilityField(capability, hostKey) == "" {
			if staticIP := c.getStaticCapabilityField(capability, "ip"); IsWildcardBindIP(staticIP) {
				host = strings.TrimSpace(staticIP)
			}
		}
		if host == "" && hostKey != "ip" {
			host = c.getListenHostField(capability, "ip")
		}
	}

	if host == "" {
		return "", fmt.Errorf("host key %s (or 'ip') missing or empty in capability %s", hostKey, capability)
	}

	port := c.getCapabilityField(capability, portKey)
	if port == "" {
		return "", fmt.Errorf("port key %s missing or empty in capability %s", portKey, capability)
	}

	return net.JoinHostPort(strings.Trim(host, "[]"), port), nil
}
