package deploy

import (
	"testing"

	"github.com/0xJacky/Nginx-UI/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
}
