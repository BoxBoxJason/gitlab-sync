package helpers

import (
	"testing"
)

func TestEnvBool(t *testing.T) {
	const name = "GITLAB_SYNC_TEST_ENV_BOOL"

	tests := []struct {
		value        string
		defaultValue bool
		want         bool
	}{
		{"", false, false},
		{"", true, true},
		{"  ", false, false},
		{"true", false, true},
		{"1", false, true},
		{"false", true, false},
		{"0", true, false},
		{" true ", false, true},
		{"nonsense", false, false},
		{"nonsense", true, true},
	}

	for _, test := range tests {
		t.Run(test.value, func(t *testing.T) {
			t.Setenv(name, test.value)

			got, err := EnvBool(name, test.defaultValue)
			if got != test.want {
				t.Errorf("envBool(%q, %v) = %v, want %v", test.value, test.defaultValue, got, test.want)
			}

			if wantErr := test.value == "nonsense"; (err != nil) != wantErr {
				t.Errorf("envBool(%q, %v) error = %v, want error: %v", test.value, test.defaultValue, err, wantErr)
			}
		})
	}
}
