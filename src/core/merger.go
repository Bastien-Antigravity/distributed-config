package core

// =============================================================================
// ESSENTIAL PROCESS:
// Recursive dictionary merge engine performing deep overrides of nested
// capability maps, file configurations, and runtime overrides.
//
// DATA FLOW:
// 1. Input: target and source map[string]interface{} structures.
// 2. Logic: Traverses nested maps recursively; source keys overwrite target keys.
// 3. Output: Merged map[string]interface{} containing the unified dictionary.
//
// KEY PARAMETERS:
// - target: Base destination map.
// - source: Overriding higher-precedence map.
// =============================================================================

import "fmt"

// -----------------------------------------------------------------------------

// DeepMerge recursively merges source into target.
// Entries in source override entries in target.
func DeepMerge(target, source map[string]interface{}) map[string]interface{} {
	if target == nil {
		target = make(map[string]interface{})
	}
	for k, v := range source {
		if sourceMap, ok := v.(map[string]interface{}); ok {
			if targetMap, ok := target[k].(map[string]interface{}); ok {
				target[k] = DeepMerge(targetMap, sourceMap)
			} else {
				target[k] = v
			}
		} else {
			target[k] = v
		}
	}
	return target
}

// -----------------------------------------------------------------------------

// ShareConfig merges the provided configuration updates into the LiveConfig.
// It accepts either map[string]map[string]string (multi-section)
// or map[string]string (single section, using "shared" as default).
func (c *Config) ShareConfig(payload interface{}) error {
	updates, err := ParseSharePayload(payload)
	if err != nil {
		return err
	}
	c.Set(updates)
	return nil
}

// ParseSharePayload converts a generic payload into a structured configuration update map.
// Supports map[string]map[string]string, map[string]string, and map[string]interface{}.
func ParseSharePayload(payload interface{}) (map[string]map[string]string, error) {
	if payload == nil {
		return nil, nil
	}

	var updates map[string]map[string]string

	switch p := payload.(type) {
	case map[string]map[string]string:
		updates = p
	case map[string]string:
		updates = map[string]map[string]string{
			"shared": p,
		}
	case map[string]interface{}:
		updates = make(map[string]map[string]string)
		for k, v := range p {
			if nestedMap, ok := v.(map[string]interface{}); ok {
				section := make(map[string]string)
				for nk, nv := range nestedMap {
					if s, ok := nv.(string); ok {
						section[nk] = s
					} else {
						section[nk] = fmt.Sprintf("%v", nv)
					}
				}
				updates[k] = section
			} else if nestedMap, ok := v.(map[string]string); ok {
				updates[k] = nestedMap
			} else {
				if updates["shared"] == nil {
					updates["shared"] = make(map[string]string)
				}
				if s, ok := v.(string); ok {
					updates["shared"][k] = s
				} else {
					updates["shared"][k] = fmt.Sprintf("%v", v)
				}
			}
		}
	default:
		return nil, fmt.Errorf("unsupported payload type for ShareConfig: %T", payload)
	}

	return updates, nil
}

// -----------------------------------------------------------------------------

func previewSetFrom(base map[string]map[string]string, updates map[string]map[string]string) map[string]map[string]string {
	newMap := make(map[string]map[string]string, len(base)+len(updates))
	for s, kv := range base {
		newMap[s] = kv
	}

	for section, kv := range updates {
		existingSec := newMap[section]
		clonedSec := make(map[string]string, len(existingSec)+len(kv))
		for k, v := range existingSec {
			clonedSec[k] = v
		}
		for k, v := range kv {
			if v == "__DELETED__" {
				delete(clonedSec, k)
			} else {
				clonedSec[k] = v
			}
		}
		if len(clonedSec) == 0 {
			delete(newMap, section)
		} else {
			newMap[section] = clonedSec
		}
	}

	return newMap
}

func deleteFrom(base map[string]map[string]string, deletions map[string][]string) map[string]map[string]string {
	newMap := make(map[string]map[string]string, len(base))
	for s, kv := range base {
		newMap[s] = kv
	}

	for section, keys := range deletions {
		if existingSec, ok := newMap[section]; ok {
			if len(keys) == 0 {
				delete(newMap, section)
			} else {
				clonedSec := make(map[string]string, len(existingSec))
				for k, v := range existingSec {
					clonedSec[k] = v
				}
				for _, k := range keys {
					delete(clonedSec, k)
				}
				if len(clonedSec) == 0 {
					delete(newMap, section)
				} else {
					newMap[section] = clonedSec
				}
			}
		}
	}

	return newMap
}
