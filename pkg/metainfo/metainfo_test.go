package metainfo

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/bencode"
)

func TestParseTorrentValidationAndTrackerCodec(t *testing.T) {
	h0 := sha1.Sum([]byte("abcd"))
	h1 := sha1.Sum([]byte("ef"))
	raw, _ := bencode.Encode(map[string]any{
		"announce": "http://tracker.local:6969/announce",
		"info": map[string]any{
			"name":         "file.bin",
			"length":       int64(6),
			"piece length": int64(4),
			"pieces":       string(append(h0[:], h1[:]...)),
		},
	})

	tor, err := ParseTorrent(raw)
	if err != nil {
		t.Fatalf("ParseTorrent: %v", err)
	}
	if tor.Name != "file.bin" || len(tor.PieceHashes) != 2 || tor.Length != 6 {
		t.Fatalf("unexpected parsed torrent: %+v", tor)
	}

	var peerID [20]byte
	copy(peerID[:], "-GO0001-123456789012")
	u, err := tor.BuildTrackerURL(peerID, 6881)
	if err != nil || !strings.Contains(u, "compact=1") || !strings.Contains(u, "port=6881") || !strings.Contains(u, "left=6") {
		t.Fatalf("unexpected tracker URL: %q (err=%v)", u, err)
	}

	// Valid tracker response
	trRaw, _ := bencode.Encode(map[string]any{
		"interval": int64(1800),
		"peers":    string([]byte{127, 0, 0, 1, 0x1A, 0xE1}),
	})
	tr, err := ParseTrackerResponse(trRaw)
	if err != nil || tr.Interval != 1800 || len(tr.Peers) != 1 || tr.Peers[0].String() != "127.0.0.1:6881" {
		t.Fatalf("unexpected tracker response: %+v (err=%v)", tr, err)
	}

	// Failure reason from tracker
	failRaw, _ := bencode.Encode(map[string]any{"failure reason": "unregistered torrent"})
	if _, err := ParseTrackerResponse(failRaw); err == nil {
		t.Fatal("expected tracker failure reason error")
	}

	// Negative ParseTorrent cases
	badDicts := []map[string]any{
		{"announce": "http://x"}, // missing info
		{"info": map[string]any{"length": int64(0), "piece length": int64(4), "pieces": string(h0[:])}},  // zero length
		{"info": map[string]any{"length": int64(10), "piece length": int64(0), "pieces": string(h0[:])}}, // zero piece len
		{"info": map[string]any{"length": int64(10), "piece length": int64(4), "pieces": "short"}},       // non-20 multiple
		{"info": map[string]any{"length": int64(10), "piece length": int64(4), "pieces": string(h0[:])}}, // count mismatch (1 vs 3)
	}
	for i, d := range badDicts {
		b, _ := bencode.Encode(d)
		if _, err := ParseTorrent(b); err == nil {
			t.Fatalf("case %d: expected ParseTorrent error", i)
		}
	}
}

func TestParseMagnetHexBase32AndCompactPeersErrors(t *testing.T) {
	ihHex := "0123456789abcdef0123456789abcdef01234567"
	ihBytes, _ := hex.DecodeString(ihHex)
	ihB32 := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(ihBytes)

	mHex, err := ParseMagnet("magnet:?xt=urn:btih:" + ihHex + "&dn=test.iso&tr=http://t1&tr=http://t2")
	if err != nil || mHex.Name != "test.iso" || len(mHex.Trackers) != 2 {
		t.Fatalf("ParseMagnet hex: %+v (err=%v)", mHex, err)
	}
	mB32, err := ParseMagnet("magnet:?xt=urn:btih:" + ihB32)
	if err != nil || mB32.InfoHash != mHex.InfoHash {
		t.Fatalf("ParseMagnet base32 mismatch: %+v (err=%v)", mB32, err)
	}

	for _, bad := range []string{"http://example.com", "magnet:?dn=noxt", "magnet:?xt=urn:btih:short", "magnet:?xt=urn:btih:" + strings.Repeat("z", 40)} {
		if _, err := ParseMagnet(bad); err == nil {
			t.Fatalf("expected ParseMagnet(%q) to fail", bad)
		}
	}
	if _, err := DecodeCompactPeers([]byte{1, 2, 3, 4, 5}); err == nil {
		t.Fatal("expected compact peers non-multiple-of-6 error")
	}
}
