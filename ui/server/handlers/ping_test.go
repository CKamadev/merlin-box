package handlers

import "testing"

func TestNormalizePingHost(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "hostname", input: " edge.example.com ", want: "edge.example.com"},
		{name: "url", input: "https://edge.example.com:8443/path", want: "edge.example.com"},
		{name: "ipv6", input: "[2001:db8::1]", want: "2001:db8::1"},
		{name: "newline", input: "edge.example.com\n-x", wantErr: true},
		{name: "empty", input: " ", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normalizePingHost(test.input)
			if test.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", test.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != test.want {
				t.Fatalf("normalizePingHost(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}
