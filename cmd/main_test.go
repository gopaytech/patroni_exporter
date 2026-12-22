package main

import (
	"io/ioutil"
	"os"
	"path/filepath"
	"testing"
)

func TestSendsCredentialsInClear(t *testing.T) {
	for host, want := range map[string]bool{
		"http://localhost":       false, // never leaves the machine
		"http://127.0.0.1":       false,
		"http://127.1.2.3":       false,
		"http://[::1]":           false,
		"https://db1.internal":   false, // encrypted
		"http://10.1.2.3":        true,
		"http://db1.internal":    true,
		"http://db1.internal:80": true,
		"not a url":              false, // nothing to warn about, the client will fail on its own
	} {
		if got := sendsCredentialsInClear(host); got != want {
			t.Errorf("sendsCredentialsInClear(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestPasswordFileReadableByOthers(t *testing.T) {
	dir, err := ioutil.TempDir("", "pwfile")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	for mode, want := range map[os.FileMode]bool{
		0600: false,
		0400: false,
		0700: false,
		0640: true, // group can read
		0440: true,
		0644: true, // everyone can read
		0604: true,
		0660: true,
	} {
		file := filepath.Join(dir, "pw")
		if err := ioutil.WriteFile(file, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
		if got := passwordFileReadableByOthers(file); got != want {
			t.Errorf("mode %04o: got %v, want %v", mode, got, want)
		}
		os.Remove(file)
	}

	if passwordFileReadableByOthers(filepath.Join(dir, "missing")) {
		t.Error("a file that cannot be inspected must not warn")
	}
}
