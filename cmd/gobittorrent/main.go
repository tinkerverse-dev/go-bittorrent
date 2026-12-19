package main

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"io"
	"os"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/bencode"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/client"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/metainfo"
)

func run(stdout, stderr io.Writer) int {
	payload := bytes.Repeat([]byte("P2P-BLOCK-CHUNK-"), 64) // 1024 bytes
	const pieceLen = 256
	var hashes []byte
	for i := 0; i < len(payload); i += pieceLen {
		sum := sha1.Sum(payload[i : i+pieceLen])
		hashes = append(hashes, sum[:]...)
	}
	rawMeta, err := bencode.Encode(map[string]any{
		"announce": "http://127.0.0.1:6969/announce",
		"info": map[string]any{
			"name":         "demo.bin",
			"length":       int64(len(payload)),
			"piece length": int64(pieceLen),
			"pieces":       string(hashes),
		},
	})
	if err != nil {
		fmt.Fprintf(stderr, "encode metainfo: %v\n", err)
		return 1
	}
	t, err := metainfo.ParseTorrent(rawMeta)
	if err != nil {
		fmt.Fprintf(stderr, "parse torrent: %v\n", err)
		return 1
	}
	var sid, cid [20]byte
	copy(sid[:], "-GO0001-SEEDER000001")
	copy(cid[:], "-GO0001-LEECHER00001")

	ln, addr, err := client.ServeSeed(t, payload, sid, -1)
	if err != nil {
		fmt.Fprintf(stderr, "serve seed: %v\n", err)
		return 1
	}
	defer ln.Close()
	got, err := client.Download(t, []string{addr}, cid)
	if err != nil {
		fmt.Fprintf(stderr, "download failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Downloaded %d bytes across %d pieces verified=%v\n", len(got), len(t.PieceHashes), bytes.Equal(payload, got))
	return 0
}

func main() {
	os.Exit(run(os.Stdout, os.Stderr))
}
