package wire

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestHandshakeRoundTripAndErrors(t *testing.T) {
	var ih, pid [20]byte
	copy(ih[:], "01234567890123456789")
	copy(pid[:], "-GO0001-PEER12345678")

	raw := (Handshake{InfoHash: ih, PeerID: pid}).Encode()
	if len(raw) != 68 {
		t.Fatalf("expected 68-byte handshake, got %d", len(raw))
	}
	got, err := ReadHandshake(bytes.NewReader(raw))
	if err != nil || got.InfoHash != ih || got.PeerID != pid {
		t.Fatalf("ReadHandshake mismatch: %+v (err=%v)", got, err)
	}

	// Zero pstrlen
	if _, err := ReadHandshake(bytes.NewReader([]byte{0})); err == nil {
		t.Fatal("expected error for zero pstrlen")
	}
	// Wrong protocol string
	badProto := append([]byte(nil), raw...)
	badProto[1] = 'X'
	if _, err := ReadHandshake(bytes.NewReader(badProto)); err == nil {
		t.Fatal("expected error for wrong protocol string")
	}
	// Truncated handshake
	if _, err := ReadHandshake(bytes.NewReader(raw[:20])); err == nil {
		t.Fatal("expected error for truncated handshake")
	}
}

func TestMessagesBitfieldAndPieceHelpers(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteMessage(&buf, Message{KeepAlive: true}); err != nil {
		t.Fatalf("WriteMessage KeepAlive: %v", err)
	}
	if err := WriteMessage(&buf, FormatHave(7)); err != nil {
		t.Fatalf("WriteMessage Have: %v", err)
	}
	if err := WriteMessage(&buf, FormatRequest(2, 16384, 8192)); err != nil {
		t.Fatalf("WriteMessage Request: %v", err)
	}

	m1, err := ReadMessage(&buf)
	if err != nil || !m1.KeepAlive {
		t.Fatalf("expected KeepAlive, got %+v (err=%v)", m1, err)
	}
	m2, err := ReadMessage(&buf)
	if err != nil {
		t.Fatalf("ReadMessage Have: %v", err)
	}
	haveIdx, err := ParseHave(m2)
	if err != nil || haveIdx != 7 {
		t.Fatalf("ParseHave mismatch: idx=%d err=%v", haveIdx, err)
	}
	m3, err := ReadMessage(&buf)
	if err != nil || m3.ID != MsgRequest || len(m3.Payload) != 12 {
		t.Fatalf("ReadMessage Request mismatch: %+v (err=%v)", m3, err)
	}

	// Oversized message rejected
	var huge [4]byte
	binary.BigEndian.PutUint32(huge[:], 32*1024*1024)
	if _, err := ReadMessage(bytes.NewReader(huge[:])); err == nil {
		t.Fatal("expected oversized message error")
	}

	// Bitfield set/has + out-of-bounds safety
	bf := make(Bitfield, 2)
	bf.SetPiece(0)
	bf.SetPiece(9)
	bf.SetPiece(-1)
	bf.SetPiece(99)
	if !bf.HasPiece(0) || bf.HasPiece(1) || !bf.HasPiece(9) || bf.HasPiece(-1) || bf.HasPiece(99) {
		t.Fatalf("unexpected bitfield state: %08b", bf)
	}

	// ParsePiece valid and invalid cases
	pieceBuf := make([]byte, 8)
	pPayload := make([]byte, 12)
	binary.BigEndian.PutUint32(pPayload[0:4], 3)
	binary.BigEndian.PutUint32(pPayload[4:8], 4)
	copy(pPayload[8:], "ABCD")
	n, err := ParsePiece(3, pieceBuf, Message{ID: MsgPiece, Payload: pPayload})
	if err != nil || n != 4 || string(pieceBuf[4:8]) != "ABCD" {
		t.Fatalf("ParsePiece failed: n=%d buf=%q err=%v", n, string(pieceBuf), err)
	}
	if _, err := ParsePiece(4, pieceBuf, Message{ID: MsgPiece, Payload: pPayload}); err == nil {
		t.Fatal("expected index mismatch error")
	}
	if _, err := ParsePiece(3, make([]byte, 5), Message{ID: MsgPiece, Payload: pPayload}); err == nil {
		t.Fatal("expected out-of-bounds block error")
	}
	emptyBlock := make([]byte, 8)
	binary.BigEndian.PutUint32(emptyBlock[0:4], 3)
	if _, err := ParsePiece(3, pieceBuf, Message{ID: MsgPiece, Payload: emptyBlock}); err == nil {
		t.Fatal("expected empty piece block error")
	}
}
