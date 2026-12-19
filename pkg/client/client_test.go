package client_test

import (
	"bytes"
	"crypto/sha1"
	"testing"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/bencode"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/client"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/metainfo"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/wire"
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

func TestConcurrentLoopbackDownloadMultiBlockAndCorruptFallback(t *testing.T) {
	// 50 KiB payload with 20 KiB pieces -> exercises 16 KiB multi-block splits + partial final piece
	payload := bytes.Repeat([]byte("BITTORRENT-MULTIBLOCK-CHUNK-"), 1850)
	tor := makeSyntheticTorrent(t, payload, 20480)

	var sid1, sid2, cid [20]byte
	copy(sid1[:], "-GO0001-BADSEEDER001")
	copy(sid2[:], "-GO0001-GOODSEED0002")
	copy(cid[:], "-GO0001-CLIENT000001")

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

func TestPartialBitfieldSwarmAssembly(t *testing.T) {
	payload := bytes.Repeat([]byte("SWARM-PIECE-"), 200) // 2400 bytes, 10 pieces of 256 (last partial)
	tor := makeSyntheticTorrent(t, payload, 256)
	numPieces := len(tor.PieceHashes)

	bfEven := make(wire.Bitfield, (numPieces+7)/8)
	bfOdd := make(wire.Bitfield, (numPieces+7)/8)
	for i := 0; i < numPieces; i++ {
		if i%2 == 0 {
			bfEven.SetPiece(i)
		} else {
			bfOdd.SetPiece(i)
		}
	}

	var sid1, sid2, cid [20]byte
	copy(sid1[:], "-GO0001-EVENSEED0001")
	copy(sid2[:], "-GO0001-ODDSEED00002")
	copy(cid[:], "-GO0001-SWARMCLIENT1")

	lnEven, addrEven, err := client.ServePartialSeed(tor, payload, sid1, bfEven, -1)
	if err != nil {
		t.Fatalf("ServePartialSeed even: %v", err)
	}
	defer lnEven.Close()

	lnOdd, addrOdd, err := client.ServePartialSeed(tor, payload, sid2, bfOdd, -1)
	if err != nil {
		t.Fatalf("ServePartialSeed odd: %v", err)
	}
	defer lnOdd.Close()

	got, err := client.Download(tor, []string{addrEven, addrOdd}, cid)
	if err != nil {
		t.Fatalf("swarm Download failed: %v", err)
	}
	if !bytes.Equal(payload, got) {
		t.Fatal("swarm payload mismatch")
	}
}

func TestDownloadErrorPaths(t *testing.T) {
	payload := bytes.Repeat([]byte("ERR-TEST"), 64)
	tor := makeSyntheticTorrent(t, payload, 256)
	var sid, cid [20]byte
	copy(sid[:], "-GO0001-ONLYBAD00001")
	copy(cid[:], "-GO0001-CLIENT000002")

	if _, err := client.Download(tor, nil, cid); err == nil {
		t.Fatal("expected error with zero peers")
	}

	// Only corrupt peer available -> must fail with checksum error
	lnBad, addrBad, err := client.ServeSeed(tor, payload, sid, 0)
	if err != nil {
		t.Fatalf("ServeSeed: %v", err)
	}
	defer lnBad.Close()
	if _, err := client.Download(tor, []string{addrBad}, cid); err == nil {
		t.Fatal("expected Download failure when all peers corrupt piece 0")
	}

	// InfoHash mismatch seeder must be rejected
	otherTor := makeSyntheticTorrent(t, bytes.Repeat([]byte("OTHER"), 64), 256)
	lnOther, addrOther, err := client.ServeSeed(otherTor, bytes.Repeat([]byte("OTHER"), 64), sid, -1)
	if err != nil {
		t.Fatalf("ServeSeed other: %v", err)
	}
	defer lnOther.Close()
	if _, err := client.Download(tor, []string{addrOther}, cid); err == nil {
		t.Fatal("expected failure when peer serves mismatched InfoHash")
	}
}
