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
