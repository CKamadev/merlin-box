package handlers

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateRuleFileStreamsBoundedContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.txt")
	if err := os.WriteFile(path, []byte("google.com\n# comment\nexample.org\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, err := validateRuleFile("domain", path)
	if err != nil || lines != 2 {
		t.Fatalf("unexpected streamed rule validation: lines=%d err=%v", lines, err)
	}
}

func TestValidateRuleFileRejectsOversizedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.txt")
	content := make([]byte, 64*1024+1)
	for i := range content {
		content[i] = 'a'
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := validateRuleFile("domain", path); err == nil {
		t.Fatal("expected oversized rule line to be rejected")
	}
}
