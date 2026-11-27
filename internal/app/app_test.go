package app

import (
	"bytes"
	"strings"
	"testing"
)

func TestExecuteHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := Execute([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if !strings.Contains(stdout.String(), "Usage: mediafetch") {
		t.Errorf("help output missing usage: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("help unexpectedly wrote to stderr: %q", stderr.String())
	}
}

func TestExecuteVersion(t *testing.T) {
	oldVersion := Version
	Version = "test-version"
	t.Cleanup(func() { Version = oldVersion })

	var stdout, stderr bytes.Buffer
	if err := Execute([]string{"--version"}, &stdout, &stderr); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if got, want := stdout.String(), "mediafetch test-version\n"; got != want {
		t.Errorf("version output = %q, want %q", got, want)
	}
}

func TestExecuteRejectsUnexpectedArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := Execute([]string{"unexpected"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Errorf("Execute error = %v, want unexpected argument error", err)
	}
}

func TestExecuteValidatesInitialURLBeforeStartingUI(t *testing.T) {
	err := Execute([]string{"--url", "javascript:alert(1)"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "http:// or https://") {
		t.Errorf("Execute error = %v, want URL validation error", err)
	}
}
