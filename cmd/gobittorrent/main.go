package main

import (
	"bytes"
	"crypto/sha1"
	"fmt"

	"github.com/tinkerverse-dev/go-bittorrent/pkg/bencode"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/client"
	"github.com/tinkerverse-dev/go-bittorrent/pkg/metainfo"
)

func main() {
	payload := bytes.Repeat([]byte("TINKERVERSE-P2P-"), 64) // 1024 bytes
	const pieceLen = 256
	var hashes []byte
	for i := 0; i < len(payload); i += pieceLen {
		sum := sha1.Sum(payload[i : i+pieceLen])
		hashes = append(hashes, sum[:]...)
	}
	rawMeta, _ := bencode.Encode(map[string]any{
		"announce": "http://127.0.0.1:6969/announce",
		"info": map[string]any{
			"name":         "demo.bin",
			"length":       int64(len(payload)),
			"piece length": int64(pieceLen),
			"pieces":       string(hashes),
		},
	})
	t, _ := metainfo.ParseTorrent(rawMeta)
	var sid, cid [20]byte
	copy(sid[:], "-GO0001-SEEDER000001")
	copy(cid[:], "-GO0001-LEECHER00001")

	ln, addr, _ := client.ServeSeed(t, payload, sid, -1)
	defer ln.Close()
	got, err := client.Download(t, []string{addr}, cid)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Downloaded %d bytes verified=%v\n", len(got), bytes.Equal(payload, got))
}
