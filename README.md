# go-bittorrent

A BitTorrent peer-wire client and metainfo toolkit implemented in pure Go covering Bencode serialization, `.torrent` SHA-1 `InfoHash` derivation, BEP 0009 magnet link parsing, BEP 0023 compact peer decoding, and concurrent multi-piece TCP downloading with SHA-1 integrity verification.

## Architecture

```text
cmd/gobittorrent/
`-- main.go            # CLI running a loopback seeder-to-leecher multi-piece transfer demo
pkg/bencode/
`-- bencode.go         # Canonical Bencode decoder/encoder preserving deterministic dict order
pkg/metainfo/
`-- metainfo.go        # .torrent metadata parser, magnet parser (BEP 0009), compact peers (BEP 0023)
pkg/wire/
`-- wire.go            # 68-byte BitTorrent handshake + peer wire message framing
pkg/client/
|-- client.go          # Concurrent piece downloader & loopback seeder over net.Conn
`-- client_test.go     # Unit tests + concurrent TCP loopback transfer and corruption checks
```

## Quick Start

```bash
go test -race -v ./...
go run ./cmd/gobittorrent
```

## Scope Boundaries

DHT routing tables and UDP tracker protocols are omitted so metainfo decoding, binary peer handshakes, concurrent `net.Conn` transfers, and piece-level SHA-1 verification stay focused and directly testable offline.

## License

MIT License. See [LICENSE](LICENSE).
