package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"sort"
	"strconv"
	"strings"

	"github.com/0xJacky/Nginx-UI/model"
	"github.com/0xJacky/Nginx-UI/settings"
)

// ConfigSchemaFingerprint returns a fingerprint of the form the current source
// offers for a kind, empty when no source serves it. It covers the kind, the
// plugin and every field's key, type and secret flag, so an update that adds,
// removes, retypes or reclassifies a field changes it.
func ConfigSchemaFingerprint(kind string) string {
	offered, served := KindOf(kind)
	if !served {
		return ""
	}

	fields := append([]KindField(nil), offered.Fields...)
	sort.Slice(fields, func(i, j int) bool {
		return fields[i].Key < fields[j].Key
	})

	var builder strings.Builder
	builder.WriteString(offered.Kind)
	builder.WriteByte(0)
	builder.WriteString(offered.PluginID)
	builder.WriteByte(0)
	for _, field := range fields {
		builder.WriteString(field.Key)
		builder.WriteByte(0)
		builder.WriteString(field.Type)
		builder.WriteByte(0)
		builder.WriteString(strconv.FormatBool(field.Secret))
		builder.WriteByte(0)
	}

	digest := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(digest[:])
}

// RedactTargetConfig returns the configuration of a target as a read may
// return it. A target whose stored schema fingerprint matches the form the
// current source offers redacts only declared secret fields. A legacy target,
// a target whose kind is unserved, or one saved with a different form hides
// every non-empty value, because a field may have stopped being secret; empty
// values stay empty.
func RedactTargetConfig(target *model.CertDeployTarget) map[string]string {
	if target == nil || target.Config == nil {
		return nil
	}

	current := ConfigSchemaFingerprint(target.Kind)
	if current == "" || target.ConfigSchema != current {
		redacted := make(map[string]string, len(target.Config))
		for key, value := range target.Config {
			if value == "" {
				redacted[key] = ""
				continue
			}
			redacted[key] = settings.RedactedSensitiveValue
		}
		return redacted
	}
	return RedactConfig(target.Kind, target.Config)
}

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
