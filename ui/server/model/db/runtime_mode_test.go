package db

import "testing"

func TestRuntimeModeNormalization(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: " GFW ", want: RuntimeModeGFW},
		{input: "unknown", want: RuntimeModeRule},
		{input: "", want: RuntimeModeRule},
	}
	for _, test := range tests {
		if got := NormalizeRuntimeMode(test.input); got != test.want {
			t.Fatalf("NormalizeRuntimeMode(%q) = %q, want %q", test.input, got, test.want)
		}
	}
	if !IsRuntimeMode(RuntimeModeGFW) {
		t.Fatal("GFW mode should be accepted")
	}
}
