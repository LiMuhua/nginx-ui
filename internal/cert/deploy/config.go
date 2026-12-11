package deploy

import (
	"maps"
	"sort"

	"github.com/0xJacky/Nginx-UI/settings"
)

// RedactConfig returns a copy of a target configuration that a read may
// return. Declared secret fields hide their non-empty values behind the
// redaction placeholder, and every value the current schema does not declare
// hides too: the kind may be disabled, uninstalled, or have renamed or
// removed the field, so its sensitivity is unknown. Declared non-secret
// fields and empty values stay readable.
func RedactConfig(kind string, config map[string]string) map[string]string {
	if config == nil {
		return nil
	}

	offered, served := KindOf(kind)
	if !served {
		redacted := make(map[string]string, len(config))
		for key, value := range config {
			if value == "" {
				redacted[key] = ""
				continue
			}
			redacted[key] = settings.RedactedSensitiveValue
		}
		return redacted
	}

	fields := make(map[string]KindField, len(offered.Fields))
	for _, field := range offered.Fields {
		fields[field.Key] = field
	}

	redacted := make(map[string]string, len(config))
	for key, value := range config {
		field, declared := fields[key]
		switch {
		case !declared:
			// The schema no longer declares the key, so hide it rather than
			// guess whether it is a credential.
			redacted[key] = settings.RedactedSensitiveValue
		case field.Secret && value != "":
			redacted[key] = settings.RedactedSensitiveValue
		default:
			redacted[key] = value
		}
	}
	return redacted
}

// RedactedConfigField returns the first key, in key order, whose value is the
// redaction placeholder.
func RedactedConfigField(config map[string]string) (string, bool) {
	keys := make([]string, 0, len(config))
	for key, value := range config {
		if value == settings.RedactedSensitiveValue {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return "", false
	}
	sort.Strings(keys)
	return keys[0], true
}

// ConfigRestoreConflict explains why a configuration that carries redaction
// placeholders cannot be resolved against a stored target.
type ConfigRestoreConflict struct {
	// Placeholder is the first placeholder key, in key order.
	Placeholder string
	// Changed names the field that differs from the stored target: "kind",
	// or a configuration key.
	Changed string
}

// RestoreRedactedConfig resolves a submitted configuration that may carry
// redaction placeholders from a redacted read against the stored values of a
// target. A submission without a placeholder is used as sent. A submission
// with one may only echo the stored target while its kind and every other
// value stay the same, so the stored configuration is returned. A placeholder
// is never compared with the stored value, so the answer cannot confirm a
// guessed secret; every other value must match, otherwise every credential
// has to be entered again.
func RestoreRedactedConfig(originKind, updateKind string, stored, submitted map[string]string) (map[string]string, *ConfigRestoreConflict) {
	placeholder, carries := RedactedConfigField(submitted)
	if !carries {
		return maps.Clone(submitted), nil
	}

	if updateKind != originKind {
		return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: "kind"}
	}

	if len(submitted) != len(stored) {
		return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: firstDifferingKey(stored, submitted)}
	}
	for _, key := range sortedKeys(submitted) {
		storedValue, declared := stored[key]
		if !declared {
			return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: key}
		}
		if submitted[key] == settings.RedactedSensitiveValue {
			continue
		}
		if submitted[key] != storedValue {
			return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: key}
		}
	}
	return maps.Clone(stored), nil
}

// firstDifferingKey returns the first key, in key order, that only one of the
// configurations declares.
func firstDifferingKey(stored, submitted map[string]string) string {
	for _, key := range sortedUnionKeys(stored, submitted) {
		_, inStored := stored[key]
		_, inSubmitted := submitted[key]
		if inStored != inSubmitted {
			return key
		}
	}
	return ""
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedUnionKeys(first, second map[string]string) []string {
	keys := make([]string, 0, len(first)+len(second))
	for key := range first {
		keys = append(keys, key)
	}
	for key := range second {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
