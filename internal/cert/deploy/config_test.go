package deploy

import (
	"sync"
	"testing"

	"github.com/0xJacky/Nginx-UI/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pairSecretKind is served with two secret fields, so a test can keep one
// secret empty while another one is redacted.
const pairSecretKind = "plugin:test-pair-secret"

var registerPairSecretSource = sync.OnceFunc(func() {
	RegisterSource(kindListSource{{Kind: pairSecretKind, Name: "Pair Secret", Fields: []KindField{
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

func TestRestoreRedactedConfig(t *testing.T) {
	registerFakeSource()
	registerPairSecretSource()
	sentinel := settings.RedactedSensitiveValue

	stored := map[string]string{"zone_id": "z", "api_token": "tok"}

	tests := []struct {
		name        string
		originKind  string
		updateKind  string
		stored      map[string]string
		submitted   map[string]string
		want        map[string]string
		placeholder string
		changed     string
	}{
		{
			name:       "a submission without a placeholder is used as sent",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  map[string]string{"zone_id": "changed", "api_token": "new"},
			want:       map[string]string{"zone_id": "changed", "api_token": "new"},
		},
		{
			name:       "nil stays nil",
			originKind: testKind,
			updateKind: testKind,
			stored:     stored,
			submitted:  nil,
			want:       nil,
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
			name:       "an empty secret echoed beside a redacted secret restores the stored map",
			originKind: pairSecretKind,
			updateKind: pairSecretKind,
			stored:     map[string]string{"token": "", "api_token": "tok"},
			submitted:  map[string]string{"token": "", "api_token": sentinel},
			want:       map[string]string{"token": "", "api_token": "tok"},
		},
		{
			name:        "a kind change needs every value entered again",
			originKind:  testKind,
			updateKind:  "plugin:other",
			stored:      stored,
			submitted:   map[string]string{"zone_id": "z", "api_token": sentinel},
			placeholder: "api_token",
			changed:     "kind",
		},
		{
			name:        "a changed non-secret value needs every value entered again",
			originKind:  testKind,
			updateKind:  testKind,
			stored:      stored,
			submitted:   map[string]string{"zone_id": "changed", "api_token": sentinel},
			placeholder: "api_token",
			changed:     "zone_id",
		},
		{
			name:        "a missing key needs every value entered again",
			originKind:  testKind,
			updateKind:  testKind,
			stored:      stored,
			submitted:   map[string]string{"api_token": sentinel},
			placeholder: "api_token",
			changed:     "zone_id",
		},
		{
			name:        "an extra key needs every value entered again",
			originKind:  testKind,
			updateKind:  testKind,
			stored:      stored,
			submitted:   map[string]string{"zone_id": "z", "api_token": sentinel, "extra": sentinel},
			placeholder: "api_token",
			changed:     "extra",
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
			name:        "a guess for a key the schema does not declare is rejected without comparison",
			originKind:  testKind,
			updateKind:  testKind,
			stored:      map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"},
			submitted:   map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": "old"},
			placeholder: "api_token",
			changed:     "legacy_secret",
		},
		{
			name:        "a different guess for a key the schema does not declare is rejected the same way",
			originKind:  testKind,
			updateKind:  testKind,
			stored:      map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": "old"},
			submitted:   map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": "other"},
			placeholder: "api_token",
			changed:     "legacy_secret",
		},
		{
			name:        "an empty undeclared key of a served kind is still rejected",
			originKind:  testKind,
			updateKind:  testKind,
			stored:      map[string]string{"zone_id": "z", "api_token": "tok", "legacy_secret": ""},
			submitted:   map[string]string{"zone_id": "z", "api_token": sentinel, "legacy_secret": ""},
			placeholder: "api_token",
			changed:     "legacy_secret",
		},
		{
			name:       "an unserved kind keeps its visible empty values",
			originKind: "plugin:gone",
			updateKind: "plugin:gone",
			stored:     map[string]string{"api_secret": "tok", "empty": ""},
			submitted:  map[string]string{"api_secret": sentinel, "empty": ""},
			want:       map[string]string{"api_secret": "tok", "empty": ""},
		},
		{
			name:        "an explicitly entered secret is rejected while placeholders remain",
			originKind:  testKind,
			updateKind:  testKind,
			stored:      map[string]string{"zone_id": "z", "tags": `["a"]`, "api_token": "tok"},
			submitted:   map[string]string{"zone_id": "z", "tags": sentinel, "api_token": "new-token"},
			placeholder: "tags",
			changed:     "api_token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, conflict := RestoreRedactedConfig(tt.originKind, tt.updateKind, tt.stored, tt.submitted)
			if tt.changed == "" {
				require.Nil(t, conflict)
				assert.Equal(t, tt.want, got)
				return
			}
			require.NotNil(t, conflict)
			assert.Equal(t, tt.placeholder, conflict.Placeholder)
			assert.Equal(t, tt.changed, conflict.Changed)
			assert.Nil(t, got)
		})
	}

	// A guess equal to the stored secret and a guess that differs must be
	// indistinguishable, or the answer confirms a guessed credential.
	t.Run("a secret guess never confirms equality", func(t *testing.T) {
		secretStored := map[string]string{"zone_id": "z", "tags": `["a"]`, "api_token": "tok"}
		for _, guess := range []string{"tok", "wrong"} {
			got, conflict := RestoreRedactedConfig(testKind, testKind, secretStored,
				map[string]string{"zone_id": sentinel, "tags": `["a"]`, "api_token": guess})
			assert.Nil(t, got)
			assert.Equal(t, &ConfigRestoreConflict{Placeholder: "zone_id", Changed: "api_token"}, conflict)
		}
	})
}
