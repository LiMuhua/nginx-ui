package deploy

import (
	"context"
	"sync"
	"testing"

	"github.com/0xJacky/Nginx-UI/model"
	"github.com/0xJacky/Nginx-UI/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pairSecretKind is served with two secret fields and one non-secret field,
// so a test can keep one secret empty, redact both secrets and change the
// non-secret value in one submission.
const pairSecretKind = "plugin:test-pair-secret"

var registerPairSecretSource = sync.OnceFunc(func() {
	RegisterSource(kindListSource{{Kind: pairSecretKind, Name: "Pair Secret", Fields: []KindField{
		{Key: "zone_id", DisplayName: "Zone ID"},
		{Key: "token", DisplayName: "Token", Secret: true},
		{Key: "api_token", DisplayName: "API token", Secret: true},
	}}})
})

func TestRedactConfig(t *testing.T) {
	registerFakeSource()
	sentinel := settings.RedactedSensitiveValue

	tests := []struct {
		name   string
		kind   string
		config map[string]string
		want   map[string]string
	}{
		{
			name:   "nil stays nil",
			kind:   testKind,
			config: nil,
			want:   nil,
		},
		{
			name:   "a declared secret hides its non-empty value",
			kind:   testKind,
			config: map[string]string{"zone_id": "z", "api_token": "tok"},
			want:   map[string]string{"zone_id": "z", "api_token": sentinel},
		},
		{
			name:   "a declared non-secret value stays visible",
			kind:   testKind,
			config: map[string]string{"zone_id": "z"},
			want:   map[string]string{"zone_id": "z"},
		},
		{
			name:   "empty values stay empty",
			kind:   testKind,
			config: map[string]string{"zone_id": "", "api_token": ""},
			want:   map[string]string{"zone_id": "", "api_token": ""},
		},
		{
			name:   "a key the schema no longer declares hides",
			kind:   testKind,
			config: map[string]string{"zone_id": "z", "legacy_secret": "tok"},
			want:   map[string]string{"zone_id": "z", "legacy_secret": sentinel},
		},
		{
			name:   "an unavailable kind hides every non-empty value",
			kind:   "plugin:gone",
			config: map[string]string{"api_secret": "tok", "empty": ""},
			want:   map[string]string{"api_secret": sentinel, "empty": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, RedactConfig(tt.kind, tt.config))
		})
	}
}

func TestRedactedConfigField(t *testing.T) {
	sentinel := settings.RedactedSensitiveValue

	_, ok := RedactedConfigField(nil)
	require.False(t, ok)
	_, ok = RedactedConfigField(map[string]string{"zone_id": "z"})
	require.False(t, ok)

	field, ok := RedactedConfigField(map[string]string{"zone_id": sentinel, "api_token": sentinel})
	require.True(t, ok)
	require.Equal(t, "api_token", field)
}

func TestRedactedDeclaredConfigField(t *testing.T) {
	registerFakeSource()
	sentinel := settings.RedactedSensitiveValue

	_, ok := RedactedDeclaredConfigField(testKind, nil)
	require.False(t, ok)
	_, ok = RedactedDeclaredConfigField("plugin:gone", map[string]string{"legacy_secret": sentinel})
	require.False(t, ok, "an unserved kind declares no field")
	_, ok = RedactedDeclaredConfigField(testKind, map[string]string{"legacy_secret": sentinel})
	require.False(t, ok, "an undeclared echo is not a declared placeholder")

	field, ok := RedactedDeclaredConfigField(testKind, map[string]string{
		"legacy_secret": sentinel,
		"api_token":     sentinel,
		"zone_id":       "z",
	})
	require.True(t, ok)
	require.Equal(t, "api_token", field)
}

func TestRestoreRedactedConfig(t *testing.T) {
	registerFakeSource()
	registerPairSecretSource()
	sentinel := settings.RedactedSensitiveValue

	stored := map[string]string{"zone_id": "z", "api_token": "tok"}

	tests := []struct {
		name       string
		originKind string
		updateKind string
		stored     map[string]string
		submitted  map[string]string
		want       map[string]string
		conflict   *ConfigRestoreConflict
	}{
		{
			name:       "a full typed submission without a placeholder is used as sent",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "changed", "api_token": "new"},
			want:       map[string]string{"zone_id": "changed", "api_token": "new"},
		},
		{
			name:       "a partial submission without a placeholder may not omit a stored secret",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "changed"},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictKeyMismatch, Placeholder: "", Field: "api_token"},
		},
		{
			name:       "a typed undeclared key without a placeholder is rejected",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "z", "api_token": "new", "extra": "typed"},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictUndeclaredField, Placeholder: "", Field: "extra"},
		},
		{
			name:       "an empty stored configuration accepts declared typed keys",
			originKind: testKind,
			updateKind: testKind,
			stored:     nil,
			submitted:  map[string]string{"zone_id": "z", "api_token": "new"},
			want:       map[string]string{"zone_id": "z", "api_token": "new"},
		},
		{
			name:       "an empty stored configuration rejects a placeholder",
			originKind: testKind,
			updateKind: testKind,
			stored:     nil,
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictPlaceholderInvalid, Placeholder: "api_token", Field: "api_token"},
		},
		{
			name:       "an empty stored and submitted configuration stays empty",
			originKind: testKind,
			updateKind: testKind,
			stored:     nil,
			submitted:  nil,
			want:       map[string]string{},
		},
		{
			name:       "an untouched echo keeps the stored values",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel},
			want:       map[string]string{"zone_id": "z", "api_token": "tok"},
		},
		{
			name:       "a placeholder over an empty stored value keeps it without comparing",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "api_token": ""},
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel},
			want:       map[string]string{"zone_id": "z", "api_token": ""},
		},
		{
			name:       "an empty secret echoed beside a redacted secret keeps the stored map",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"token": "", "api_token": "tok"},
			submitted:  map[string]string{"token": "", "api_token": sentinel},
			want:       map[string]string{"token": "", "api_token": "tok"},
		},
		{
			name:       "a changed non-secret value keeps the stored secret",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "changed", "api_token": sentinel},
			want:       map[string]string{"zone_id": "changed", "api_token": "tok"},
		},
		{
			name:       "multiple placeholders keep every stored secret",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"token": "old-token", "api_token": "tok"},
			submitted:  map[string]string{"token": sentinel, "api_token": sentinel},
			want:       map[string]string{"token": "old-token", "api_token": "tok"},
		},
		{
			name:       "multiple placeholders follow a changed non-secret value",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"zone_id": "z", "token": "old-token", "api_token": "tok"},
			submitted:  map[string]string{"zone_id": "z2", "token": sentinel, "api_token": sentinel},
			want:       map[string]string{"zone_id": "z2", "token": "old-token", "api_token": "tok"},
		},
		{
			name:       "a typed new secret beside a placeholder uses the new value",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"token": "old-token", "api_token": "tok"},
			submitted:  map[string]string{"token": sentinel, "api_token": "new-token"},
			want:       map[string]string{"token": "old-token", "api_token": "new-token"},
		},
		{
			name:       "a changed non-secret value and a typed new secret keep the other stored secret",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"zone_id": "z", "token": "old-token", "api_token": "tok"},
			submitted:  map[string]string{"zone_id": "z2", "token": "new-token", "api_token": sentinel},
			want:       map[string]string{"zone_id": "z2", "token": "new-token", "api_token": "tok"},
		},
		{
			name:       "a kind change needs every value entered again",
			originKind: testKind,
			updateKind: "plugin:other",
			stored:     stored,
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictKindChanged, Placeholder: "api_token", Kind: "plugin:other"},
		},
		{
			name:       "a kind change without a placeholder is used as sent",
			originKind: testKind,
			updateKind: "plugin:other",
			stored:     stored,
			submitted:  map[string]string{"zone_id": "changed", "other": "x"},
			want:       map[string]string{"zone_id": "changed", "other": "x"},
		},
		{
			name:       "a non-secret field the form clears is removed while a placeholder keeps the secret",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"api_token": sentinel},
			want:       map[string]string{"api_token": "tok"},
		},
		{
			name:       "a non-secret field the form adds is saved beside a placeholder",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"api_token": "tok"},
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel},
			want:       map[string]string{"zone_id": "z", "api_token": "tok"},
		},
		{
			name:       "an omitted stored secret is refused instead of deleted",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"token": "old-token", "api_token": "tok"},
			submitted:  map[string]string{"token": sentinel},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictKeyMismatch, Placeholder: "token", Field: "api_token"},
		},
		{
			name:       "a typed secret the submission alone carries is added",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"token": "old-token"},
			submitted:  map[string]string{"token": sentinel, "api_token": "new-token"},
			want:       map[string]string{"token": "old-token", "api_token": "new-token"},
		},
		{
			name:       "a placeholder the submission alone carries has no stored value",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"token": "old-token"},
			submitted:  map[string]string{"token": sentinel, "api_token": sentinel},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictPlaceholderInvalid, Placeholder: "api_token", Field: "api_token"},
		},
		{
			name:       "a typed key the kind does not declare is rejected even when the submission alone carries it",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel, "extra": "typed"},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictUndeclaredField, Placeholder: "api_token", Field: "extra"},
		},
		{
			name:       "a placeholder key the kind does not declare is rejected even when the submission alone carries it",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel, "extra": sentinel},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictUndeclaredField, Placeholder: "api_token", Field: "extra"},
		},
		{
			name:       "an omitted stored secret with an empty value is dropped beside a kept placeholder",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"zone_id": "z", "token": "", "api_token": "tok"},
			submitted:  map[string]string{"zone_id": "z2", "api_token": sentinel},
			want:       map[string]string{"zone_id": "z2", "api_token": "tok"},
		},
		{
			name:       "a stored key the kind does not declare is dropped when the form leaves it out",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"},
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel},
			want:       map[string]string{"zone_id": "z", "api_token": "tok"},
		},
		{
			name:       "unchanged placeholders and non-secret values restore the stored map",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "tags": `["a"]`, "api_token": "tok"},
			submitted:  map[string]string{"zone_id": "z", "tags": `["a"]`, "api_token": sentinel},
			want:       map[string]string{"zone_id": "z", "tags": `["a"]`, "api_token": "tok"},
		},
		{
			name:       "a guess for a key the schema does not declare is rejected without comparison",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"},
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": "old"},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictUndeclaredField, Placeholder: "api_token", Field: "legacy_secret"},
		},
		{
			name:       "a different guess for a key the schema does not declare is rejected the same way",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"},
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": "other"},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictUndeclaredField, Placeholder: "api_token", Field: "legacy_secret"},
		},
		{
			name:       "an empty undeclared key of a served kind is still rejected",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": ""},
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": ""},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictUndeclaredField, Placeholder: "api_token", Field: "legacy_secret"},
		},
		{
			name:       "an echoed placeholder on an undeclared key keeps the stored legacy value",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"},
			submitted:  map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": sentinel},
			want:       map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"},
		},
		{
			name:       "a placeholder in a non-secret field is rejected",
			originKind: testKind,
			updateKind: testKind,
			stored:     map[string]string{"zone_id": "z", "tags": `["a"]`, "api_token": "tok"},
			submitted:  map[string]string{"zone_id": "z", "tags": sentinel, "api_token": "new-token"},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictPlaceholderInvalid, Placeholder: "tags", Field: "tags"},
		},
		{
			name:       "the conflict names the first placeholder in key order",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"zone_id": "z", "api_token": "tok"},
			submitted:  map[string]string{"api_token": sentinel, "zone_id": sentinel},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictPlaceholderInvalid, Placeholder: "api_token", Field: "zone_id"},
		},
		{
			name:       "the stored kind must still be served",
			originKind: "plugin:gone",
			updateKind: "plugin:gone",
			stored:     map[string]string{"api_secret": "tok", "empty": ""},
			submitted:  map[string]string{"api_secret": sentinel, "empty": ""},
			conflict:   &ConfigRestoreConflict{Reason: RestoreConflictKindUnavailable, Placeholder: "api_secret", Kind: "plugin:gone"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, conflict := RestoreRedactedConfig(tt.originKind, tt.updateKind, tt.stored, tt.submitted)
			if tt.conflict == nil {
				require.Nil(t, conflict)
				assert.Equal(t, tt.want, got)
				return
			}
			require.NotNil(t, conflict)
			assert.Equal(t, tt.conflict, conflict)
			assert.Nil(t, got)
		})
	}

	// A typed secret is used as sent and never compared with the stored one;
	// an equal guess and a different guess behave identically.
	t.Run("a typed secret is never compared with the stored one", func(t *testing.T) {
		secretStored := map[string]string{"token": "old-token", "api_token": "tok"}
		for _, guess := range []string{"tok", "wrong"} {
			got, conflict := RestoreRedactedConfig(pairSecretKind, pairSecretKind, secretStored,
				map[string]string{"token": sentinel, "api_token": guess})
			assert.Nil(t, conflict)
			assert.Equal(t, map[string]string{"token": "old-token", "api_token": guess}, got)
		}
	})

	// A guess for a field that may not carry a submitted value is rejected
	// without comparing it with the stored one: both guesses behave alike.
	t.Run("an undeclared guess never confirms equality", func(t *testing.T) {
		secretStored := map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"}
		for _, guess := range []string{"old", "wrong"} {
			got, conflict := RestoreRedactedConfig(testKind, testKind, secretStored,
				map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": guess})
			assert.Nil(t, got)
			assert.Equal(t, &ConfigRestoreConflict{Reason: RestoreConflictUndeclaredField, Placeholder: "api_token", Field: "legacy_secret"}, conflict)
		}
	})
}

// fingerprintKind is served by a source a test can redefine.
const fingerprintKind = "plugin:test-fingerprint"

// schemaSource serves one target kind whose form a test can change.
type schemaSource struct {
	mu   sync.Mutex
	kind TargetKind
}

func (s *schemaSource) Kinds() []TargetKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []TargetKind{s.kind}
}

func (*schemaSource) Validate(context.Context, string, map[string]string, *CertificateContext) error {
	return nil
}

func (*schemaSource) Push(context.Context, string, map[string]string, Certificate, bool) (string, error) {
	return "", nil
}

func (s *schemaSource) setKind(kind TargetKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kind = kind
}

var registerSchemaSource = sync.OnceValue(func() *schemaSource {
	source := &schemaSource{kind: TargetKind{
		Kind:     fingerprintKind,
		Name:     "Fingerprint",
		PluginID: "io.example.fingerprint",
		Fields: []KindField{
			{Key: "zone_id"},
			{Key: "api_token", Type: "textarea", Secret: true},
		},
	}}
	RegisterSource(source)
	return source
})

func TestConfigSchemaFingerprint(t *testing.T) {
	source := registerSchemaSource()
	base := source.kind
	t.Cleanup(func() { source.setKind(base) })

	first := ConfigSchemaFingerprint(fingerprintKind)
	require.Len(t, first, 64)
	assert.Equal(t, first, ConfigSchemaFingerprint(fingerprintKind))
	assert.Empty(t, ConfigSchemaFingerprint("plugin:not-served"))

	changed := map[string]TargetKind{
		"a secret flag flips": {
			Kind:     fingerprintKind,
			PluginID: base.PluginID,
			Fields: []KindField{
				{Key: "zone_id"},
				{Key: "api_token", Type: "textarea"},
			},
		},
		"a field is added": {
			Kind:     fingerprintKind,
			PluginID: base.PluginID,
			Fields: []KindField{
				{Key: "zone_id"},
				{Key: "api_token", Type: "textarea", Secret: true},
				{Key: "region"},
			},
		},
		"a field is removed": {
			Kind:     fingerprintKind,
			PluginID: base.PluginID,
			Fields: []KindField{
				{Key: "zone_id"},
			},
		},
		"a field is retyped": {
			Kind:     fingerprintKind,
			PluginID: base.PluginID,
			Fields: []KindField{
				{Key: "zone_id"},
				{Key: "api_token", Secret: true},
			},
		},
		"another plugin serves the kind": {
			Kind:     fingerprintKind,
			PluginID: "io.example.other",
			Fields: []KindField{
				{Key: "zone_id"},
				{Key: "api_token", Type: "textarea", Secret: true},
			},
		},
	}

	for name, kind := range changed {
		t.Run(name, func(t *testing.T) {
			source.setKind(kind)
			assert.NotEqual(t, first, ConfigSchemaFingerprint(fingerprintKind))
		})
	}
}

func TestRedactTargetConfig(t *testing.T) {
	registerFakeSource()
	sentinel := settings.RedactedSensitiveValue
	schema := ConfigSchemaFingerprint(testKind)
	require.NotEmpty(t, schema)

	tests := []struct {
		name   string
		target *model.CertDeployTarget
		want   map[string]string
	}{
		{
			name:   "nil target stays nil",
			target: nil,
			want:   nil,
		},
		{
			name:   "nil config stays nil",
			target: &model.CertDeployTarget{Kind: testKind, ConfigSchema: schema},
			want:   nil,
		},
		{
			name: "a matching fingerprint redacts only declared secrets",
			target: &model.CertDeployTarget{Kind: testKind, ConfigSchema: schema, Config: map[string]string{
				"zone_id": "z", "api_token": "tok",
			}},
			want: map[string]string{"zone_id": "z", "api_token": sentinel},
		},
		{
			name: "an empty fingerprint hides every non-empty value",
			target: &model.CertDeployTarget{Kind: testKind, Config: map[string]string{
				"zone_id": "z", "api_token": "tok", "empty": "",
			}},
			want: map[string]string{"zone_id": sentinel, "api_token": sentinel, "empty": ""},
		},
		{
			name: "a mismatched fingerprint hides every non-empty value",
			target: &model.CertDeployTarget{Kind: testKind, ConfigSchema: "stale", Config: map[string]string{
				"zone_id": "z", "api_token": "tok", "empty": "",
			}},
			want: map[string]string{"zone_id": sentinel, "api_token": sentinel, "empty": ""},
		},
		{
			name: "an unserved kind hides every non-empty value",
			target: &model.CertDeployTarget{Kind: "plugin:gone", Config: map[string]string{
				"api_secret": "tok", "empty": "",
			}},
			want: map[string]string{"api_secret": sentinel, "empty": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, RedactTargetConfig(tt.target))
		})
	}
}
