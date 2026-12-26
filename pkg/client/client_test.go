package client_test

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"net"
	"testing"
	"time"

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

func TestSwarmRecoveryWhenInFlightCorruptPeerFailsAndHaveOnlyPeer(t *testing.T) {
	payload := append(bytes.Repeat([]byte("A"), 256), bytes.Repeat([]byte("B"), 256)...)
	payload = append(payload, bytes.Repeat([]byte("C"), 256)...)
	tor := makeSyntheticTorrent(t, payload, 256)

	var sidA, sidB, sidC, cid [20]byte
	copy(sidA[:], "-GO0001-PEERA0000001")
	copy(sidB[:], "-GO0001-PEERB0000002")
	copy(sidC[:], "-GO0001-PEERC0000003")
	copy(cid[:], "-GO0001-LEECHER00009")

	// Peer A (healthy) holds pieces {0, 1}
	bfA := make(wire.Bitfield, 1)
	bfA.SetPiece(0)
	bfA.SetPiece(1)
	lnA, addrA, err := client.ServePartialSeed(tor, payload, sidA, bfA, -1)
	if err != nil {
		t.Fatalf("ServePartialSeed A: %v", err)
	}
	defer lnA.Close()

	// Peer B holds {1}, delays 120ms then sends corrupt piece 1 while Peer A is idle waiting on in-flight work
	lnB, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen B: %v", err)
	}
	defer lnB.Close()
	go func() {
		c, err := lnB.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = wire.ReadHandshake(c)
		_, _ = c.Write((wire.Handshake{InfoHash: tor.InfoHash, PeerID: sidB}).Encode())
		bfB := make(wire.Bitfield, 1)
		bfB.SetPiece(1)
		_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgBitfield, Payload: bfB})
		_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgUnchoke})
		for {
			m, err := wire.ReadMessage(c)
			if err != nil {
				return
			}
			if m.ID != wire.MsgRequest {
				continue
			}
			idx := binary.BigEndian.Uint32(m.Payload[0:4])
			time.Sleep(120 * time.Millisecond)
			bad := make([]byte, 8+256)
			binary.BigEndian.PutUint32(bad[0:4], idx)
			_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgPiece, Payload: bad})
			return
		}
	}()

	// Peer C advertises ONLY via MsgHave(2) (no MsgBitfield) after a short delay
	lnC, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen C: %v", err)
	}
	defer lnC.Close()
	go func() {
		c, err := lnC.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = wire.ReadHandshake(c)
		time.Sleep(60 * time.Millisecond)
		_, _ = c.Write((wire.Handshake{InfoHash: tor.InfoHash, PeerID: sidC}).Encode())
		_ = wire.WriteMessage(c, wire.FormatHave(2))
		_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgUnchoke})
		for {
			m, err := wire.ReadMessage(c)
			if err != nil {
				return
			}
			if m.ID != wire.MsgRequest {
				continue
			}
			idx := int(binary.BigEndian.Uint32(m.Payload[0:4]))
			begin := int(binary.BigEndian.Uint32(m.Payload[4:8]))
			length := int(binary.BigEndian.Uint32(m.Payload[8:12]))
			resp := make([]byte, 8+length)
			binary.BigEndian.PutUint32(resp[0:4], uint32(idx))
			binary.BigEndian.PutUint32(resp[4:8], uint32(begin))
			copy(resp[8:], payload[idx*256+begin:idx*256+begin+length])
			_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgPiece, Payload: resp})
		}
	}()

	got, err := client.Download(tor, []string{addrA, lnB.Addr().String(), lnC.Addr().String()}, cid)
	if err != nil {
		t.Fatalf("Download should recover requeued in-flight piece from Peer A: %v", err)
	}
	if !bytes.Equal(payload, got) {
		t.Fatal("downloaded payload mismatch after in-flight corrupt recovery")
	}

	// Uncompletable swarm (both peers only hold piece 0) must return error promptly without deadlock
	bfOnly0 := make(wire.Bitfield, 1)
	bfOnly0.SetPiece(0)
	ln1, addr1, _ := client.ServePartialSeed(tor, payload, sidA, bfOnly0, -1)
	defer ln1.Close()
	ln2, addr2, _ := client.ServePartialSeed(tor, payload, sidB, bfOnly0, -1)
	defer ln2.Close()

	done := make(chan error, 1)
	go func() {
		_, err := client.Download(tor, []string{addr1, addr2}, cid)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error for incomplete swarm missing pieces 1 and 2")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Download deadlocked on uncompletable swarm")
	}
}

func TestServeSeedRejectsOversizedPieceLengthAndBounds(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 256)
	badTor := &metainfo.Torrent{
		Name:        "bad.bin",
		Length:      256,
		PieceLength: 1 << 40,
		PieceHashes: [][20]byte{{}},
	}
	var sid [20]byte
	copy(sid[:], "-TEST01-OVERFLOW0000")
	ln, addr, err := client.ServePartialSeed(badTor, payload, sid, nil, -1)
	if err != nil {
		t.Fatalf("ServePartialSeed: %v", err)
	}
	defer ln.Close()

	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))

	var cid [20]byte
	copy(cid[:], "-TEST01-CLIENT000000")
	if _, err := conn.Write((wire.Handshake{InfoHash: badTor.InfoHash, PeerID: cid}).Encode()); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	if _, err := wire.ReadHandshake(conn); err != nil {
		t.Fatalf("read handshake: %v", err)
	}
	// Drain unchoke
	_, _ = wire.ReadMessage(conn)

	// Send a piece request; server must close cleanly without panic/overflow.
	req := make([]byte, 12)
	binary.BigEndian.PutUint32(req[8:12], 64)
	_ = wire.WriteMessage(conn, wire.Message{ID: wire.MsgRequest, Payload: req})
	if _, err := wire.ReadMessage(conn); err == nil {
		t.Fatal("expected server to reject oversized PieceLength and close connection")
	}
}
