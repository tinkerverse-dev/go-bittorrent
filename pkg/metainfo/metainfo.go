package metainfo

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/bencode"
)

// Torrent holds parsed single-file .torrent metadata and canonical SHA-1 InfoHash.
type Torrent struct {
	Announce    string
	Name        string
	Length      int64
	PieceLength int64
	PieceHashes [][20]byte
	InfoHash    [20]byte
}

// ParseTorrent decodes Bencoded .torrent bytes and validates structural invariants.
func ParseTorrent(raw []byte) (*Torrent, error) {
	rootRaw, err := bencode.DecodeBytes(raw)
	if err != nil {
		return nil, err
	}
	root, ok := rootRaw.(map[string]any)
	if !ok {
		return nil, errors.New("torrent root must be bencode dictionary")
	}
	infoMap, ok := root["info"].(map[string]any)
	if !ok {
		return nil, errors.New("missing info dictionary")
	}

	infoBytes, err := bencode.Encode(infoMap)
	if err != nil {
		return nil, err
	}
	infoHash := sha1.Sum(infoBytes)

	length, _ := infoMap["length"].(int64)
	pieceLen, _ := infoMap["piece length"].(int64)
	if length <= 0 || pieceLen <= 0 {
		return nil, errors.New("torrent length and piece length must be positive")
	}

	piecesStr, _ := infoMap["pieces"].(string)
	if len(piecesStr) == 0 || len(piecesStr)%20 != 0 {
		return nil, errors.New("invalid piece hashes blob length")
	}
	count := len(piecesStr) / 20
	expectedPieces := (length + pieceLen - 1) / pieceLen
	if int64(count) != expectedPieces {
		return nil, fmt.Errorf("piece count %d does not match length %d / piece length %d (expected %d)", count, length, pieceLen, expectedPieces)
	}

	hashes := make([][20]byte, count)
	for i := 0; i < count; i++ {
		copy(hashes[i][:], piecesStr[i*20:(i+1)*20])
	}

	announce, _ := root["announce"].(string)
	name, _ := infoMap["name"].(string)
	return &Torrent{
		Announce:    announce,
		Name:        name,
		Length:      length,
		PieceLength: pieceLen,
		PieceHashes: hashes,
		InfoHash:    infoHash,
	}, nil
}

// BuildTrackerURL constructs an HTTP tracker announce URL with BEP 0023 compact=1.
func (t *Torrent) BuildTrackerURL(peerID [20]byte, port uint16) (string, error) {
	if strings.TrimSpace(t.Announce) == "" {
		return "", errors.New("torrent has no announce URL")
	}
	base, err := url.Parse(t.Announce)
	if err != nil {
		return "", err
	}
	params := url.Values{
		"info_hash":  []string{string(t.InfoHash[:])},
		"peer_id":    []string{string(peerID[:])},
		"port":       []string{strconv.Itoa(int(port))},
		"uploaded":   []string{"0"},
		"downloaded": []string{"0"},
		"compact":    []string{"1"},
		"left":       []string{strconv.FormatInt(t.Length, 10)},
	}
	base.RawQuery = params.Encode()
	return base.String(), nil
}

// TrackerResponse holds decoded interval and compact peer endpoints from a tracker reply.
type TrackerResponse struct {
	Interval int64
	Peers    []Peer
}

// ParseTrackerResponse decodes a Bencoded tracker HTTP response body.
func ParseTrackerResponse(raw []byte) (TrackerResponse, error) {
	decoded, err := bencode.DecodeBytes(raw)
	if err != nil {
		return TrackerResponse{}, err
	}
	dict, ok := decoded.(map[string]any)
	if !ok {
		return TrackerResponse{}, errors.New("tracker response must be dictionary")
	}
	if reason, ok := dict["failure reason"].(string); ok && reason != "" {
		return TrackerResponse{}, fmt.Errorf("tracker failure: %s", reason)
	}
	interval, _ := dict["interval"].(int64)
	peersRaw, ok := dict["peers"].(string)
	if !ok {
		return TrackerResponse{}, errors.New("tracker response missing compact peers string")
	}
	peers, err := DecodeCompactPeers([]byte(peersRaw))
	if err != nil {
		return TrackerResponse{}, err
	}
	return TrackerResponse{Interval: interval, Peers: peers}, nil
}

// Magnet represents a BEP 0009 magnet link.
type Magnet struct {
	InfoHash [20]byte
	Name     string
	Trackers []string
}

// ParseMagnet parses `magnet:?xt=urn:btih:...` URIs supporting 40-char hex and 32-char Base32 infohashes.
func ParseMagnet(uri string) (*Magnet, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "magnet" {
		return nil, errors.New("invalid magnet URI")
	}
	q := u.Query()
	xt := q.Get("xt")
	if !strings.HasPrefix(strings.ToLower(xt), "urn:btih:") {
		return nil, errors.New("magnet URI missing urn:btih hash")
	}
	hashPart := xt[len("urn:btih:"):]
	var rawHash []byte
	switch len(hashPart) {
	case 40:
		rawHash, err = hex.DecodeString(hashPart)
	case 32:
		rawHash, err = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(hashPart))
	default:
		return nil, errors.New("magnet btih hash must be 40 hex chars or 32 base32 chars")
	}
	if err != nil || len(rawHash) != 20 {
		return nil, errors.New("invalid magnet btih hash")
	}
	var ih [20]byte
	copy(ih[:], rawHash)
	return &Magnet{
		InfoHash: ih,
		Name:     q.Get("dn"),
		Trackers: q["tr"],
	}, nil
}

// Peer represents a network peer IP and TCP port.
type Peer struct {
	IP   net.IP
	Port uint16
}

// String formats Peer as ip:port.
func (p Peer) String() string {
	return net.JoinHostPort(p.IP.String(), strconv.Itoa(int(p.Port)))
}

// DecodeCompactPeers parses BEP 0023 6-byte packed IPv4+port records.
func DecodeCompactPeers(blob []byte) ([]Peer, error) {
	if len(blob)%6 != 0 {
		return nil, fmt.Errorf("compact peers length %d is not a multiple of 6", len(blob))
	}
	peers := make([]Peer, 0, len(blob)/6)
	for i := 0; i < len(blob); i += 6 {
		ip := net.IPv4(blob[i], blob[i+1], blob[i+2], blob[i+3])
		port := binary.BigEndian.Uint16(blob[i+4 : i+6])
		peers = append(peers, Peer{IP: ip, Port: port})
	}
	return peers, nil
}
