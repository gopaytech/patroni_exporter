package main

import "testing"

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
