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

// RedactedDeclaredConfigField returns the first key, in key order, whose value
// is the redaction placeholder and whose key the served kind declares. The
// form gate of an update uses it: a placeholder a redacted read returned for a
// key the kind does not declare is a legacy echo, not a submitted value, so it
// must not force every value to be entered again once the declared ones are.
func RedactedDeclaredConfigField(kind string, config map[string]string) (string, bool) {
	offered, served := KindOf(kind)
	if !served {
		return "", false
	}

	declared := make(map[string]struct{}, len(offered.Fields))
	for _, field := range offered.Fields {
		declared[field.Key] = struct{}{}
	}

	keys := make([]string, 0, len(config))
	for key, value := range config {
		if value != settings.RedactedSensitiveValue {
			continue
		}
		if _, ok := declared[key]; ok {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return "", false
	}
	sort.Strings(keys)
	return keys[0], true
}

// ConfigRestoreConflictReason names the structural problem that keeps a
// submitted configuration from being resolved against a stored target.
type ConfigRestoreConflictReason int

const (
	// RestoreConflictKindChanged reports that the update names another kind,
	// so no submitted placeholder stands for a value of the stored kind.
	RestoreConflictKindChanged ConfigRestoreConflictReason = iota + 1
	// RestoreConflictKindUnavailable reports that no source serves the stored
	// kind right now, so the stored form cannot be checked, and a placeholder
	// cannot stand for a declared secret.
	RestoreConflictKindUnavailable
	// RestoreConflictKeyMismatch reports that the submission omits a stored
	// declared secret field that holds a non-empty value. The result would
	// silently delete the credential instead of resolving its placeholder,
	// so the omission is refused.
	RestoreConflictKeyMismatch
	// RestoreConflictUndeclaredField reports a submitted key the served kind
	// does not declare and the stored configuration does not carry.
	RestoreConflictUndeclaredField
	// RestoreConflictPlaceholderInvalid reports a redaction placeholder the
	// stored configuration cannot resolve: a placeholder on a field the
	// submission adds, or on a field that is not a declared secret of the
	// served kind.
	RestoreConflictPlaceholderInvalid
)

// ConfigRestoreConflict explains why a submitted configuration cannot be
// resolved against a stored target.
type ConfigRestoreConflict struct {
	// Reason is the structural problem.
	Reason ConfigRestoreConflictReason
	// Placeholder is the first placeholder key, in key order. Empty when the
	// submission carries none, which a same-kind submission may do: its
	// presence checks still run.
	Placeholder string
	// Field names the offending key. Empty when the reason names no key.
	Field string
	// Kind names the update kind when it differs from the stored one.
	Kind string
}

// RestoreRedactedConfig resolves a submitted configuration against the stored
// values of a target. A placeholder from a redacted read may stand only for a
// declared secret field of the served stored kind, and resolves to the stored
// plaintext; every other submitted value is used as typed.
//
// A same-kind submission is always checked key by key, with or without a
// placeholder, so it cannot silently drop a stored secret or add a key the
// kind does not declare. The result starts from the stored values and applies
// the submission:
//
//   - A key only the submission carries is added when the kind declares it
//     non-secret or secret with a typed value. A placeholder there has no
//     stored value to resolve, and an undeclared key is rejected.
//   - A key only the stored configuration carries is dropped when the kind
//     does not declare it (legacy cleanup), when it is a declared non-secret
//     field the form cleared, or when it is a declared secret whose stored
//     value is empty: there is no credential to keep. A declared secret with
//     a non-empty stored value that the submission omits is rejected instead,
//     because an editor echoes the placeholder for every stored secret, so
//     an omission would silently delete the credential.
//   - A key both carry follows the overlay rules below.
//
// A kind change without a placeholder is used as sent, because it carries the
// full values of the new kind; with a placeholder it is rejected. A typed
// value for a key the kind does not declare and a placeholder on a non-secret
// field are rejected without comparing the submitted value with the stored
// one, so the answer cannot confirm a guess. An echoed placeholder for an
// undeclared stored key is the legacy echo of a redacted read, not a guess:
// it keeps the cloned stored value.
func RestoreRedactedConfig(originKind, updateKind string, stored, submitted map[string]string) (map[string]string, *ConfigRestoreConflict) {
	placeholder, carries := RedactedConfigField(submitted)

	if updateKind != originKind {
		if !carries {
			// A kind change without a placeholder carries the full values of
			// the new kind, so there is no stored form to resolve against.
			return maps.Clone(submitted), nil
		}
		return nil, &ConfigRestoreConflict{
			Reason:      RestoreConflictKindChanged,
			Placeholder: placeholder,
			Kind:        updateKind,
		}
	}

	offered, served := KindOf(originKind)
	if !served {
		return nil, &ConfigRestoreConflict{
			Reason:      RestoreConflictKindUnavailable,
			Placeholder: placeholder,
			Kind:        originKind,
		}
	}

	declared := make(map[string]KindField, len(offered.Fields))
	for _, field := range offered.Fields {
		declared[field.Key] = field
	}

	restored := maps.Clone(stored)
	if restored == nil {
		restored = make(map[string]string)
	}
	for _, key := range sortedUnionKeys(stored, submitted) {
		submittedValue, inSubmitted := submitted[key]
		_, inStored := stored[key]
		field, isDeclared := declared[key]

		switch {
		case !inSubmitted:
			// The form left the key out. A declared non-secret field was
			// cleared, an empty stored secret has nothing to lose, and an
			// undeclared key is legacy baggage of the stored map; all go. A
			// non-empty declared secret stays refused: the form echoes the
			// placeholder for every non-empty stored secret, so an omission
			// cannot mean clearing one.
			if isDeclared && field.Secret && stored[key] != "" {
				return nil, &ConfigRestoreConflict{
					Reason:      RestoreConflictKeyMismatch,
					Placeholder: placeholder,
					Field:       key,
				}
			}
			delete(restored, key)
		case !inStored:
			// The form added the key. There is no stored value a placeholder
			// could resolve against, and an undeclared key may not carry a
			// submitted value.
			if !isDeclared {
				return nil, &ConfigRestoreConflict{
					Reason:      RestoreConflictUndeclaredField,
					Placeholder: placeholder,
					Field:       key,
				}
			}
			if submittedValue == settings.RedactedSensitiveValue {
				return nil, &ConfigRestoreConflict{
					Reason:      RestoreConflictPlaceholderInvalid,
					Placeholder: placeholder,
					Field:       key,
				}
			}
			restored[key] = submittedValue
		default:
			// Both carry the key, so the stored value may stand behind a
			// placeholder.
			if !isDeclared {
				if submittedValue == settings.RedactedSensitiveValue {
					// A read redacts every key the kind does not declare, so
					// this is an echo of the stored map rather than a
					// submitted guess. Keep the cloned stored value without
					// comparing anything.
					continue
				}
				// Never compare a typed unknown value with the stored one: the
				// difference would tell the caller whether a guess is right.
				return nil, &ConfigRestoreConflict{
					Reason:      RestoreConflictUndeclaredField,
					Placeholder: placeholder,
					Field:       key,
				}
			}
			if submittedValue == settings.RedactedSensitiveValue {
				if field.Secret {
					// A declared secret without a submitted value keeps the
					// stored plaintext the result was cloned from.
					continue
				}
				// Redaction only hides secret values, so a placeholder on a
				// declared non-secret field is not an echo of the stored form.
				return nil, &ConfigRestoreConflict{
					Reason: RestoreConflictPlaceholderInvalid,
					// Placeholder stays the first placeholder key in key
					// order, as ConfigRestoreConflict documents; Field names
					// the offending non-secret key.
					Placeholder: placeholder,
					Field:       key,
				}
			}
			restored[key] = submittedValue
		}
	}
	return restored, nil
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
