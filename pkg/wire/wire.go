package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const pstr = "BitTorrent protocol"

// MessageID identifies peer-wire message kinds.
type MessageID uint8

const (
	MsgChoke         MessageID = 0
	MsgUnchoke       MessageID = 1
	MsgInterested    MessageID = 2
	MsgNotInterested MessageID = 3
	MsgHave          MessageID = 4
	MsgBitfield      MessageID = 5
	MsgRequest       MessageID = 6
	MsgPiece         MessageID = 7
)

// Bitfield represents the pieces a peer advertises as available (MSB-first per BEP 0003).
type Bitfield []byte

// HasPiece reports whether piece idx is marked present in bf.
func (bf Bitfield) HasPiece(idx int) bool {
	if idx < 0 {
		return false
	}
	byteIdx := idx / 8
	bitOffset := uint(7 - (idx % 8))
	if byteIdx >= len(bf) {
		return false
	}
	return (bf[byteIdx]>>bitOffset)&1 != 0
}

// SetPiece marks piece idx present in bf if within bounds.
func (bf Bitfield) SetPiece(idx int) {
	if idx < 0 {
		return
	}
	byteIdx := idx / 8
	bitOffset := uint(7 - (idx % 8))
	if byteIdx >= len(bf) {
		return
	}
	bf[byteIdx] |= 1 << bitOffset
}

// Handshake represents the 68-byte BitTorrent connection handshake.
type Handshake struct {
	InfoHash [20]byte
	PeerID   [20]byte
}

// Encode serializes the 68-byte handshake frame.
func (h Handshake) Encode() []byte {
	buf := make([]byte, 49+len(pstr))
	buf[0] = byte(len(pstr))
	pos := 1 + copy(buf[1:], pstr)
	pos += 8 // reserved extension bytes
	pos += copy(buf[pos:], h.InfoHash[:])
	copy(buf[pos:], h.PeerID[:])
	return buf
}

// ReadHandshake reads and validates a 68-byte BitTorrent handshake from r.
func ReadHandshake(r io.Reader) (Handshake, error) {
	var lenBuf [1]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return Handshake{}, err
	}
	plen := int(lenBuf[0])
	if plen == 0 {
		return Handshake{}, errors.New("pstrlen cannot be zero")
	}
	buf := make([]byte, plen+48)
	if _, err := io.ReadFull(r, buf); err != nil {
		return Handshake{}, err
	}
	if string(buf[:plen]) != pstr {
		return Handshake{}, fmt.Errorf("unexpected protocol string %q", string(buf[:plen]))
	}
	var hs Handshake
	copy(hs.InfoHash[:], buf[plen+8:plen+28])
	copy(hs.PeerID[:], buf[plen+28:plen+48])
	return hs, nil
}

// Message encodes a length-prefixed peer wire message (KeepAlive when KeepAlive == true).
type Message struct {
	KeepAlive bool
	ID        MessageID
	Payload   []byte
}

// FormatRequest builds a MsgRequest for a piece block.
func FormatRequest(index, begin, length int) Message {
	payload := make([]byte, 12)
	binary.BigEndian.PutUint32(payload[0:4], uint32(index))
	binary.BigEndian.PutUint32(payload[4:8], uint32(begin))
	binary.BigEndian.PutUint32(payload[8:12], uint32(length))
	return Message{ID: MsgRequest, Payload: payload}
}

// FormatHave builds a MsgHave announcing piece index.
func FormatHave(index int) Message {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload, uint32(index))
	return Message{ID: MsgHave, Payload: payload}
}

// ParseHave extracts the piece index from a MsgHave message.
func ParseHave(msg Message) (int, error) {
	if msg.ID != MsgHave {
		return 0, fmt.Errorf("expected MsgHave (%d), got %d", MsgHave, msg.ID)
	}
	if len(msg.Payload) != 4 {
		return 0, fmt.Errorf("expected 4-byte Have payload, got %d", len(msg.Payload))
	}
	return int(binary.BigEndian.Uint32(msg.Payload)), nil
}

// ParsePiece validates a MsgPiece frame and copies its block into buf at begin.
func ParsePiece(expectedIndex int, buf []byte, msg Message) (int, error) {
	if msg.ID != MsgPiece {
		return 0, fmt.Errorf("expected MsgPiece (%d), got %d", MsgPiece, msg.ID)
	}
	if len(msg.Payload) < 8 {
		return 0, fmt.Errorf("piece payload too short: %d", len(msg.Payload))
	}
	parsedIdx := int(binary.BigEndian.Uint32(msg.Payload[0:4]))
	if parsedIdx != expectedIndex {
		return 0, fmt.Errorf("expected piece %d, got %d", expectedIndex, parsedIdx)
	}
	begin := int(binary.BigEndian.Uint32(msg.Payload[4:8]))
	block := msg.Payload[8:]
	if len(block) == 0 {
		return 0, errors.New("piece block cannot be empty")
	}
	if begin < 0 || begin > len(buf) || begin+len(block) > len(buf) {
		return 0, fmt.Errorf("piece block [%d..%d] out of bounds for piece size %d", begin, begin+len(block), len(buf))
	}
	copy(buf[begin:], block)
	return len(block), nil
}

// WriteMessage writes m onto w.
func WriteMessage(w io.Writer, m Message) error {
	if m.KeepAlive {
		_, err := w.Write([]byte{0, 0, 0, 0})
		return err
	}
	length := uint32(1 + len(m.Payload))
	buf := make([]byte, 4+length)
	binary.BigEndian.PutUint32(buf[0:4], length)
	buf[4] = byte(m.ID)
	copy(buf[5:], m.Payload)
	_, err := w.Write(buf)
	return err
}

// ReadMessage reads one length-prefixed peer wire message from r.
func ReadMessage(r io.Reader) (Message, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return Message{}, err
	}
	length := binary.BigEndian.Uint32(lenBuf[:])
	if length == 0 {
		return Message{KeepAlive: true}, nil
	}
	if length > 16*1024*1024 {
		return Message{}, fmt.Errorf("message too large: %d bytes", length)
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return Message{}, err
	}
	return Message{ID: MessageID(buf[0]), Payload: buf[1:]}, nil
}
