package bencode

import (
	"bytes"
	"strings"
	"testing"
)

func TestEncodeAndDecodeCanonicalRoundTrip(t *testing.T) {
	val := map[string]any{
		"z":    int64(-42),
		"a":    "hello\x00world",
		"list": []any{int64(0), "x", []any{}},
		"dict": map[string]any{"b": int64(2), "a": int64(1)},
	}
	raw, err := Encode(val)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	// Keys must be lexicographically sorted: a, dict, list, z
	wantPrefix := "1:a11:hello\x00world4:dictd1:ai1e1:bi2ee4:listli0e1:xlee1:zi-42ee"
	if string(raw) != "d"+wantPrefix {
		t.Fatalf("non-canonical encoding:\n got: %q\nwant: %q", string(raw), "d"+wantPrefix)
	}

	decoded, err := DecodeBytes(raw)
	if err != nil {
		t.Fatalf("DecodeBytes: %v", err)
	}
	reEncoded, err := Encode(decoded)
	if err != nil || !bytes.Equal(raw, reEncoded) {
		t.Fatalf("round-trip mismatch: err=%v got=%q", err, string(reEncoded))
	}
}

func TestDecodeRejectsMalformedInputs(t *testing.T) {
	bad := []string{
		"",
		"ie",
		"i-0e",
		"i01e",
		"i-01e",
		"iabce",
		"i123",
		"03:abc",
		"5:hi",
		"l1:a",
		"d1:a",
		"di1e1:ae",
		"x123",
		strings.Repeat("l", 140) + strings.Repeat("e", 140),
	}
	for _, input := range bad {
		if _, err := DecodeBytes([]byte(input)); err == nil {
			t.Fatalf("expected DecodeBytes(%q) to fail", input)
		}
	}
	if _, err := Encode(struct{}{}); err == nil {
		t.Fatal("expected unsupported type error from Encode")
	}
}
