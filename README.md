# go-bittorrent

[![CI](https://github.com/tinkerverse-dev/go-bittorrent/actions/workflows/ci.yml/badge.svg)](https://github.com/tinkerverse-dev/go-bittorrent/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

A BitTorrent peer-wire client and metainfo toolkit in pure Go (zero external dependencies) covering canonical Bencode serialization, `.torrent` SHA-1 `InfoHash` derivation, BEP 0009 magnet URIs (hex and Base32), BEP 0023 compact peers, tracker URL/response codecs, and concurrent multi-block TCP downloading with piece-level SHA-1 verification.

## Architecture

```text
  .torrent / magnet:?xt=urn:btih:...
         |
         v
  pkg/bencode  -->  pkg/metainfo (InfoHash, PieceHashes, Tracker URL, Compact Peers)
                                         |
                                         v
                    pkg/client (Concurrent Worker Pool + Mutex Work Queue)
                          |                                    |
                          v                                    v
                     Peer A (TCP)                         Peer B (TCP)
                +--------------------------------------------------------+
                | 1. 68-byte Handshake (BitTorrent protocol + InfoHash)  |
                | 2. Bitfield / Have  +  Interested <-> Unchoke          |
                | 3. 16 KiB Block Request/Piece Loop (pkg/wire)          |
                | 4. SHA-1 verify piece -> bad piece requeued to swarm   |
                +--------------------------------------------------------+
```

## Package Layout

```text
cmd/gobittorrent/
|-- main.go              # Loopback seeder-to-leecher multi-piece transfer demo
`-- main_test.go         # CLI verification test
pkg/bencode/
|-- bencode.go           # Canonical Bencode codec (rejects leading zeros & deep nesting)
`-- bencode_test.go      # Round-trip and malformed Bencode test cases
pkg/metainfo/
|-- metainfo.go          # .torrent parser, magnet (hex/Base32), tracker URL & compact peers
`-- metainfo_test.go     # Validation, tracker response failure, and edge-case tests
pkg/wire/
|-- wire.go              # 68-byte handshake, KeepAlive, Bitfield, Request/Have/Piece codecs
`-- wire_test.go         # Handshake errors, oversized frames, Bitfield, and piece bounds tests
pkg/client/
|-- client.go            # Concurrent multi-block downloader + full/partial loopback seeders
`-- client_test.go       # Multi-block transfer, corrupt-peer fallback, partial-bitfield swarm
```

## Quick Start

```bash
go test -count=1 -race -v ./...
go run ./cmd/gobittorrent
```

Sample CLI output:

```text
Downloaded 1024 bytes across 4 pieces verified=true
```

## Design Trade-offs

- **Mutex-guarded work queue**: Failed or corrupt pieces are re-queued through a condition-variable queue (`workQueue`) rather than sending back into a Go channel, eliminating send-on-closed-channel races when peers fail near completion.
- **Bitfield-aware piece scheduling**: Workers only request pieces advertised by a peer's `MsgBitfield` or `MsgHave`, enabling assembly across peers holding disjoint subsets of pieces.
- **16 KiB sequential block requests per piece**: Large pieces split into standard `16384`-byte blocks; request pipelining and endgame duplicate requests are omitted to keep per-peer state simple.
- **Scope limits**: Multi-file torrents, Kademlia DHT routing tables, UDP trackers, and uTP transport are out of scope so all protocol layers run deterministically offline over loopback TCP.

## License

MIT License. See [LICENSE](LICENSE).
