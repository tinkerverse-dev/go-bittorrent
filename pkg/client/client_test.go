package client_test

import (
	"bytes"
	"crypto/sha1"
	"testing"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/bencode"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/client"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/metainfo"
)

func makeSyntheticTorrent(t *testing.T, payload []byte, pieceLen int) *metainfo.Torrent {
	t.Helper()
	var hashes []byte
	for i := 0; i < len(payload); i += pieceLen {
		end := i + pieceLen
		if end > len(payload) {
			end = len(payload)
		}
		sum := sha1.Sum(payload[i:end])
		hashes = append(hashes, sum[:]...)
	}
	raw, err := bencode.Encode(map[string]any{
		"announce": "http://tracker.local/announce",
		"info": map[string]any{
			"name":         "sample.dat",
			"length":       int64(len(payload)),
			"piece length": int64(pieceLen),
			"pieces":       string(hashes),
		},
	})
	if err != nil {
		t.Fatalf("bencode.Encode: %v", err)
	}
	tor, err := metainfo.ParseTorrent(raw)
	if err != nil {
		t.Fatalf("ParseTorrent: %v", err)
	}
	return tor
}

func TestBencodeMagnetAndCompactPeers(t *testing.T) {
	ihHex := "0123456789abcdef0123456789abcdef01234567"
	mag, err := metainfo.ParseMagnet("magnet:?xt=urn:btih:" + ihHex + "&dn=test.iso&tr=http://t1.local")
	if err != nil {
		t.Fatalf("ParseMagnet: %v", err)
	}
	if mag.Name != "test.iso" || len(mag.Trackers) != 1 {
		t.Fatalf("unexpected magnet: %+v", mag)
	}

	peers, err := metainfo.DecodeCompactPeers([]byte{127, 0, 0, 1, 0x1A, 0xE1, 10, 0, 0, 2, 0x00, 0x50})
	if err != nil || len(peers) != 2 || peers[0].Port != 6881 || peers[1].IP.String() != "10.0.0.2" {
		t.Fatalf("unexpected compact peers: %+v (err=%v)", peers, err)
	}
}

func TestConcurrentLoopbackDownloadAndCorruptPeerFallback(t *testing.T) {
	payload := bytes.Repeat([]byte("BITTORRENT-PIECE-BLOCK-"), 120)
	tor := makeSyntheticTorrent(t, payload, 256)

	var sid1, sid2, cid [20]byte
	copy(sid1[:], "-GO0001-BADSEEDER001")
	copy(sid2[:], "-GO0001-GOODSEED0002")
	copy(cid[:], "-GO0001-CLIENT000001")

	// Seeder 1 intentionally corrupts piece 1; Seeder 2 is clean
	lnBad, addrBad, err := client.ServeSeed(tor, payload, sid1, 1)
	if err != nil {
		t.Fatalf("ServeSeed bad: %v", err)
	}
	defer lnBad.Close()

	lnGood, addrGood, err := client.ServeSeed(tor, payload, sid2, -1)
	if err != nil {
		t.Fatalf("ServeSeed good: %v", err)
	}
	defer lnGood.Close()

	got, err := client.Download(tor, []string{addrBad, addrGood}, cid)
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if !bytes.Equal(payload, got) {
		t.Fatal("downloaded payload differs from original")
	}
}
