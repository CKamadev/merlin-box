package iprule

import (
	"reflect"
	"testing"
)

func TestParseIPv4Wildcard(t *testing.T) {
	got, err := Parse("192.168.*\n10.0.1.5\n172.16.0.0/12 # comment", false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"192.168.0.0/16", "10.0.1.5/32", "172.16.0.0/12"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestParseIPv6Wildcard(t *testing.T) {
	got, err := Parse("2001:db8:*\n2001:db8::1\n::*", true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2001:db8::/32", "2001:db8::1/128", "::/0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestParseRejectsNonTrailingWildcard(t *testing.T) {
	if _, err := Parse("192.*.1.*", false); err == nil {
		t.Fatal("expected non-trailing wildcard to be rejected")
	}
	if _, err := Parse("2001:*:db8::1", true); err == nil {
		t.Fatal("expected non-trailing IPv6 wildcard to be rejected")
	}
}

func TestNormalize(t *testing.T) {
	got, err := Normalize("192.0.2.*\n# note\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if got != "192.0.2.0/24" {
		t.Fatalf("got %q", got)
	}
}
