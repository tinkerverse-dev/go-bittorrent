package metainfo

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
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

// ParseTorrent decodes Bencoded .torrent bytes.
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

	piecesStr, _ := infoMap["pieces"].(string)
	if len(piecesStr) == 0 || len(piecesStr)%20 != 0 {
		return nil, errors.New("invalid piece hashes blob length")
	}
	count := len(piecesStr) / 20
	hashes := make([][20]byte, count)
	for i := 0; i < count; i++ {
		copy(hashes[i][:], piecesStr[i*20:(i+1)*20])
	}

	announce, _ := root["announce"].(string)
	name, _ := infoMap["name"].(string)
	length, _ := infoMap["length"].(int64)
	pieceLen, _ := infoMap["piece length"].(int64)
	return &Torrent{
		Announce:    announce,
		Name:        name,
		Length:      length,
		PieceLength: pieceLen,
		PieceHashes: hashes,
		InfoHash:    infoHash,
	}, nil
}

// Magnet represents a BEP 0009 magnet link.
type Magnet struct {
	InfoHash [20]byte
	Name     string
	Trackers []string
}

// ParseMagnet parses `magnet:?xt=urn:btih:...` URIs.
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
	hexHash := xt[len("urn:btih:"):]
	rawHash, err := hex.DecodeString(hexHash)
	if err != nil || len(rawHash) != 20 {
		return nil, errors.New("magnet btih hash must be 40 hex chars")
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
