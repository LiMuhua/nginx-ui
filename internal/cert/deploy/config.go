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
// with one may only echo the stored target while its kind is unchanged and
// every declared non-secret value matches, so the stored configuration is
// returned. An empty value passes when the stored value is empty too and the
// key's sensitivity is known, that is, when the kind is unserved or declares
// the key, because redaction leaves empty values visible. Secret and
// undeclared values are otherwise rejected without comparing them with the
// stored value, so the answer cannot confirm a guess; any other change also
// requires every credential to be entered again.
func RestoreRedactedConfig(originKind, updateKind string, stored, submitted map[string]string) (map[string]string, *ConfigRestoreConflict) {
	placeholder, carries := RedactedConfigField(submitted)
	if !carries {
		return maps.Clone(submitted), nil
	}

	if updateKind != originKind {
		return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: "kind"}
	}

	if differing := firstDifferingKey(stored, submitted); differing != "" {
		return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: differing}
	}

	offered, served := KindOf(originKind)
	declared := make(map[string]KindField, len(offered.Fields))
	for _, field := range offered.Fields {
		declared[field.Key] = field
	}

	for _, key := range sortedKeys(submitted) {
		if submitted[key] == settings.RedactedSensitiveValue {
			continue
		}
		storedValue, hasStored := stored[key]
		if !hasStored {
			return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: key}
		}
		field, isDeclared := declared[key]
		if submitted[key] == "" && storedValue == "" && (!served || isDeclared) {
			// RedactConfig leaves empty values visible, so an empty echo can
			// only confirm what the read already showed, and only when the
			// key's sensitivity is known: the kind is unserved, or it declares
			// the key. An undeclared key of a served kind stays rejected
			// because RedactConfig hides it even when empty.
			continue
		}
		if !served || !isDeclared || field.Secret {
			// Never compare an unknown or secret value with the stored one:
			// the difference would tell the caller whether a guess is right.
			return nil, &ConfigRestoreConflict{Placeholder: placeholder, Changed: key}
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
