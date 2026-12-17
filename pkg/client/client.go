package client

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/metainfo"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/wire"
)

type pieceResult struct {
	idx  int
	data []byte
}

// Download downloads all pieces of t concurrently from peerAddrs and returns the reassembled file bytes.
func Download(t *metainfo.Torrent, peerAddrs []string, peerID [20]byte) ([]byte, error) {
	if len(peerAddrs) == 0 {
		return nil, errors.New("no peers available")
	}
	numPieces := len(t.PieceHashes)
	jobs := make(chan int, numPieces)
	for i := 0; i < numPieces; i++ {
		jobs <- i
	}

	results := make(chan pieceResult, numPieces)
	errCh := make(chan error, len(peerAddrs))

	var wg sync.WaitGroup
	var failMu sync.Mutex
	failed := 0

	for _, addr := range peerAddrs {
		wg.Add(1)
		go func(peerAddr string) {
			defer wg.Done()
			if err := peerWorker(peerAddr, t, peerID, jobs, results); err != nil {
				failMu.Lock()
				failed++
				failMu.Unlock()
				errCh <- err
			}
		}(addr)
	}

	out := make([]byte, t.Length)
	donePieces := 0
	for donePieces < numPieces {
		select {
		case res := <-results:
			start := int64(res.idx) * t.PieceLength
			copy(out[start:], res.data)
			donePieces++
			if donePieces == numPieces {
				close(jobs)
			}
		case err := <-errCh:
			failMu.Lock()
			allDead := failed == len(peerAddrs)
			failMu.Unlock()
			if allDead {
				return nil, fmt.Errorf("all peers failed, last error: %w", err)
			}
		}
	}
	wg.Wait()
	return out, nil
}

func peerWorker(addr string, t *metainfo.Torrent, peerID [20]byte, jobs chan int, results chan<- pieceResult) error {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.Write((wire.Handshake{InfoHash: t.InfoHash, PeerID: peerID}).Encode()); err != nil {
		return err
	}
	hs, err := wire.ReadHandshake(conn)
	if err != nil {
		return err
	}
	if hs.InfoHash != t.InfoHash {
		return errors.New("peer InfoHash mismatch")
	}

	if err := wire.WriteMessage(conn, wire.Message{ID: wire.MsgInterested}); err != nil {
		return err
	}

	choked := true
	for choked {
		msg, err := wire.ReadMessage(conn)
		if err != nil {
			return err
		}
		if msg.ID == wire.MsgUnchoke {
			choked = false
		}
	}

	for idx := range jobs {
		expectedSize := pieceSize(t, idx)
		reqPayload := make([]byte, 12)
		binary.BigEndian.PutUint32(reqPayload[0:4], uint32(idx))
		binary.BigEndian.PutUint32(reqPayload[4:8], 0)
		binary.BigEndian.PutUint32(reqPayload[8:12], uint32(expectedSize))

		if err := wire.WriteMessage(conn, wire.Message{ID: wire.MsgRequest, Payload: reqPayload}); err != nil {
			jobs <- idx
			return err
		}
		msg, err := wire.ReadMessage(conn)
		if err != nil || msg.ID != wire.MsgPiece || len(msg.Payload) < 8 {
			jobs <- idx
			return fmt.Errorf("failed receiving piece %d: %v", idx, err)
		}
		data := msg.Payload[8:]
		sum := sha1.Sum(data)
		if !bytes.Equal(sum[:], t.PieceHashes[idx][:]) {
			jobs <- idx
			return fmt.Errorf("SHA-1 checksum mismatch on piece %d", idx)
		}
		results <- pieceResult{idx: idx, data: data}
	}
	return nil
}

func pieceSize(t *metainfo.Torrent, idx int) int64 {
	start := int64(idx) * t.PieceLength
	rem := t.Length - start
	if rem > t.PieceLength {
		return t.PieceLength
	}
	return rem
}

// ServeSeed starts an ephemeral TCP seeder for t serving rawPayload over loopback (returns listener and addr).
func ServeSeed(t *metainfo.Torrent, rawPayload []byte, seederID [20]byte, corruptPiece int) (net.Listener, string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", err
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveConn(c, t, rawPayload, seederID, corruptPiece)
		}
	}()
	return ln, ln.Addr().String(), nil
}

func serveConn(c net.Conn, t *metainfo.Torrent, rawPayload []byte, seederID [20]byte, corruptPiece int) {
	defer c.Close()
	hs, err := wire.ReadHandshake(c)
	if err != nil || hs.InfoHash != t.InfoHash {
		return
	}
	_, _ = c.Write((wire.Handshake{InfoHash: t.InfoHash, PeerID: seederID}).Encode())
	_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgUnchoke})

	for {
		msg, err := wire.ReadMessage(c)
		if err != nil {
			return
		}
		if msg.ID != wire.MsgRequest || len(msg.Payload) < 12 {
			continue
		}
		idx := int(binary.BigEndian.Uint32(msg.Payload[0:4]))
		begin := int(binary.BigEndian.Uint32(msg.Payload[4:8]))
		length := int(binary.BigEndian.Uint32(msg.Payload[8:12]))
		start := idx*int(t.PieceLength) + begin
		if start+length > len(rawPayload) {
			return
		}
		chunk := append([]byte(nil), rawPayload[start:start+length]...)
		if idx == corruptPiece && len(chunk) > 0 {
			chunk[0] ^= 0xFF
		}
		respPayload := make([]byte, 8+len(chunk))
		binary.BigEndian.PutUint32(respPayload[0:4], uint32(idx))
		binary.BigEndian.PutUint32(respPayload[4:8], uint32(begin))
		copy(respPayload[8:], chunk)
		if err := wire.WriteMessage(c, wire.Message{ID: wire.MsgPiece, Payload: respPayload}); err != nil {
			return
		}
	}
}
