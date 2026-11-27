package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFindMediaFetchUsesConfiguredPathWithSpaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Media Fetch", "mediafetch")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MEDIAFETCH_BIN", path)

	got, err := findMediaFetch()
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("findMediaFetch() = %q, want %q", got, path)
	}
}

func TestFindMediaFetchFallsBackToPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mediafetch")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MEDIAFETCH_BIN", "")
	t.Setenv("PATH", dir)

	got, err := findMediaFetch()
	if err != nil {
		t.Fatal(err)
	}
	want, err := exec.LookPath("mediafetch")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("findMediaFetch() = %q, want PATH result %q", got, want)
	}
}
