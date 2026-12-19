package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCLILoopbackDownload(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run(&out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%s)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Downloaded 1024 bytes") || !strings.Contains(out.String(), "verified=true") {
		t.Fatalf("unexpected CLI output: %q", out.String())
	}
}
