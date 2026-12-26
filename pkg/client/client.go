package client

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"sync"
	"time"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/metainfo"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/wire"
)

// MaxBlockSize is the canonical 16 KiB BitTorrent piece request block size.
const MaxBlockSize = 16384

type pieceResult struct {
	idx  int
	data []byte
}

type workQueue struct {
	mu       sync.Mutex
	cond     *sync.Cond
	items    []int
	inFlight int
	closed   bool
}

func newWorkQueue(numPieces int) *workQueue {
	q := &workQueue{items: make([]int, numPieces)}
	for i := 0; i < numPieces; i++ {
		q.items[i] = i
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *workQueue) popFor(bf wire.Bitfield, hasBF bool) (int, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for {
		if q.closed {
			return 0, false
		}
		for i, idx := range q.items {
			if !hasBF || bf.HasPiece(idx) {
				q.items = append(q.items[:i], q.items[i+1:]...)
				q.inFlight++
				return idx, true
			}
		}
		// Wait while other peers have pieces in flight that could fail and be requeued.
		if q.inFlight > 0 {
			q.cond.Wait()
			continue
		}
		return 0, false
	}
}

func (q *workQueue) complete() {
	q.mu.Lock()
	if q.inFlight > 0 {
		q.inFlight--
	}
	q.cond.Broadcast()
	q.mu.Unlock()
}

func (q *workQueue) requeue(idx int) {
	q.mu.Lock()
	if q.inFlight > 0 {
		q.inFlight--
	}
	if !q.closed {
		q.items = append(q.items, idx)
	}
	q.cond.Broadcast()
	q.mu.Unlock()
}

func (q *workQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
}

// Download downloads all pieces of t concurrently from peerAddrs and returns the reassembled file bytes.
func Download(t *metainfo.Torrent, peerAddrs []string, peerID [20]byte) ([]byte, error) {
	if len(peerAddrs) == 0 {
		return nil, errors.New("no peers available")
	}
	numPieces := len(t.PieceHashes)
	queue := newWorkQueue(numPieces)
	results := make(chan pieceResult, numPieces)
	errCh := make(chan error, len(peerAddrs))

	var wg sync.WaitGroup
	var doneMu sync.Mutex
	finishedWorkers := 0

	for _, addr := range peerAddrs {
		wg.Add(1)
		go func(peerAddr string) {
			defer wg.Done()
			err := peerWorker(peerAddr, t, peerID, queue, results)
			doneMu.Lock()
			finishedWorkers++
			allExited := finishedWorkers == len(peerAddrs)
			doneMu.Unlock()
			if err != nil {
				errCh <- err
			} else if allExited {
				errCh <- errors.New("peers exited before completing all pieces")
			}
		}(addr)
	}

	out := make([]byte, t.Length)
	donePieces := 0
	var lastErr error
	for donePieces < numPieces {
		select {
		case res := <-results:
			start := int64(res.idx) * t.PieceLength
			copy(out[start:], res.data)
			donePieces++
			if donePieces == numPieces {
				queue.close()
			}
		case err := <-errCh:
			lastErr = err
			doneMu.Lock()
			allDead := finishedWorkers == len(peerAddrs)
			doneMu.Unlock()
			if allDead {
				// Drain any already-verified piece sitting in results before failing
				drained := false
				for {
					select {
					case res := <-results:
						start := int64(res.idx) * t.PieceLength
						copy(out[start:], res.data)
						donePieces++
						drained = true
					default:
						drained = false
					}
					if !drained {
						break
					}
				}
				if donePieces == numPieces {
					queue.close()
					break
				}
				queue.close()
				wg.Wait()
				return nil, fmt.Errorf("all peers failed, last error: %w", lastErr)
			}
		}
	}
	wg.Wait()
	return out, nil
}

func peerWorker(addr string, t *metainfo.Torrent, peerID [20]byte, queue *workQueue, results chan<- pieceResult) error {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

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

	var bf wire.Bitfield
	hasBF := false
	ensureBF := func() {
		if len(bf) == 0 {
			bf = make(wire.Bitfield, (len(t.PieceHashes)+7)/8)
		}
		hasBF = true
	}
	choked := true
	for choked {
		msg, err := wire.ReadMessage(conn)
		if err != nil {
			return err
		}
		if msg.KeepAlive {
			continue
		}
		switch msg.ID {
		case wire.MsgBitfield:
			bf = append(wire.Bitfield(nil), msg.Payload...)
			hasBF = true
		case wire.MsgHave:
			if idx, err := wire.ParseHave(msg); err == nil {
				ensureBF()
				bf.SetPiece(idx)
			}
		case wire.MsgUnchoke:
			choked = false
		}
	}

	for {
		idx, ok := queue.popFor(bf, hasBF)
		if !ok {
			return nil
		}
		expectedSize := int(pieceSize(t, idx))
		pieceBuf := make([]byte, expectedSize)

		downloaded := 0
		for downloaded < expectedSize {
			blockLen := MaxBlockSize
			if expectedSize-downloaded < blockLen {
				blockLen = expectedSize - downloaded
			}
			req := wire.FormatRequest(idx, downloaded, blockLen)
			if err := wire.WriteMessage(conn, req); err != nil {
				queue.requeue(idx)
				return err
			}
			for {
				msg, err := wire.ReadMessage(conn)
				if err != nil {
					queue.requeue(idx)
					return fmt.Errorf("failed receiving piece %d: %w", idx, err)
				}
				if msg.KeepAlive {
					continue
				}
				if msg.ID == wire.MsgHave {
					if haveIdx, herr := wire.ParseHave(msg); herr == nil {
						ensureBF()
						bf.SetPiece(haveIdx)
					}
					continue
				}
				if msg.ID == wire.MsgPiece && len(msg.Payload) >= 8 {
					begin := int(binary.BigEndian.Uint32(msg.Payload[4:8]))
					if begin != downloaded {
						queue.requeue(idx)
						return fmt.Errorf("unexpected piece %d block offset %d (want %d)", idx, begin, downloaded)
					}
				}
				n, err := wire.ParsePiece(idx, pieceBuf, msg)
				if err != nil {
					queue.requeue(idx)
					return err
				}
				downloaded += n
				break
			}
		}

		sum := sha1.Sum(pieceBuf)
		if !bytes.Equal(sum[:], t.PieceHashes[idx][:]) {
			queue.requeue(idx)
			return fmt.Errorf("SHA-1 checksum mismatch on piece %d", idx)
		}
		results <- pieceResult{idx: idx, data: pieceBuf}
		queue.complete()
	}
}

func pieceSize(t *metainfo.Torrent, idx int) int64 {
	start := int64(idx) * t.PieceLength
	rem := t.Length - start
	if rem > t.PieceLength {
		return t.PieceLength
	}
	return rem
}

// ServeSeed starts an ephemeral TCP seeder for t serving all pieces over loopback.
func ServeSeed(t *metainfo.Torrent, rawPayload []byte, seederID [20]byte, corruptPiece int) (net.Listener, string, error) {
	numPieces := len(t.PieceHashes)
	bf := make(wire.Bitfield, (numPieces+7)/8)
	for i := 0; i < numPieces; i++ {
		bf.SetPiece(i)
	}
	return ServePartialSeed(t, rawPayload, seederID, bf, corruptPiece)
}

// ServePartialSeed starts an ephemeral TCP seeder advertising only the pieces marked in bf.
func ServePartialSeed(t *metainfo.Torrent, rawPayload []byte, seederID [20]byte, bf wire.Bitfield, corruptPiece int) (net.Listener, string, error) {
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
			go serveConn(c, t, rawPayload, seederID, bf, corruptPiece)
		}
	}()
	return ln, ln.Addr().String(), nil
}

func serveConn(c net.Conn, t *metainfo.Torrent, rawPayload []byte, seederID [20]byte, bf wire.Bitfield, corruptPiece int) {
	defer c.Close()
	hs, err := wire.ReadHandshake(c)
	if err != nil || hs.InfoHash != t.InfoHash {
		return
	}
	_, _ = c.Write((wire.Handshake{InfoHash: t.InfoHash, PeerID: seederID}).Encode())
	if len(bf) > 0 {
		_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgBitfield, Payload: bf})
	}
	_ = wire.WriteMessage(c, wire.Message{ID: wire.MsgUnchoke})

	for {
		msg, err := wire.ReadMessage(c)
		if err != nil {
			return
		}
		if msg.KeepAlive || msg.ID != wire.MsgRequest || len(msg.Payload) < 12 {
			continue
		}
		if t.PieceLength <= 0 || t.PieceLength > int64(len(rawPayload)) {
			return
		}
		idx64 := int64(binary.BigEndian.Uint32(msg.Payload[0:4]))
		begin64 := int64(binary.BigEndian.Uint32(msg.Payload[4:8]))
		length64 := int64(binary.BigEndian.Uint32(msg.Payload[8:12]))
		if idx64 < 0 || begin64 < 0 || length64 <= 0 || idx64 >= int64(len(t.PieceHashes)) {
			return
		}
		idx := int(idx64)
		if len(bf) > 0 && !bf.HasPiece(idx) {
			return
		}
		if idx64 > math.MaxInt64/t.PieceLength {
			return
		}
		start64 := idx64*t.PieceLength + begin64
		if start64 < 0 || start64 > int64(len(rawPayload)) || length64 > int64(len(rawPayload))-start64 {
			return
		}
		start := int(start64)
		length := int(length64)
		chunk := append([]byte(nil), rawPayload[start:start+length]...)
		if idx == corruptPiece && len(chunk) > 0 {
			chunk[0] ^= 0xFF
		}
		respPayload := make([]byte, 8+len(chunk))
		binary.BigEndian.PutUint32(respPayload[0:4], uint32(idx))
		binary.BigEndian.PutUint32(respPayload[4:8], uint32(begin64))
		copy(respPayload[8:], chunk)
		if err := wire.WriteMessage(c, wire.Message{ID: wire.MsgPiece, Payload: respPayload}); err != nil {
			return
		}
	}
}
