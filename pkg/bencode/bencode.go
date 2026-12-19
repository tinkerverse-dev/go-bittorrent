package bencode

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
)

const (
	maxStringLen = 64 * 1024 * 1024
	maxDepth     = 128
)

// Decode parses one Bencode value (int64, string, []any, or map[string]any) from r.
func Decode(r *bufio.Reader) (any, error) {
	return decodeDepth(r, 0)
}

func decodeDepth(r *bufio.Reader, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("bencode nesting exceeds maximum depth")
	}
	ch, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	switch ch {
	case 'i':
		line, err := r.ReadString('e')
		if err != nil {
			return nil, err
		}
		numStr := line[:len(line)-1]
		if len(numStr) == 0 {
			return nil, errors.New("empty bencode integer")
		}
		if numStr == "-0" || (len(numStr) > 1 && numStr[0] == '0') || (len(numStr) > 2 && numStr[0] == '-' && numStr[1] == '0') {
			return nil, fmt.Errorf("non-canonical bencode integer %q", numStr)
		}
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid bencode integer: %w", err)
		}
		return n, nil
	case 'l':
		list := make([]any, 0)
		for {
			peek, err := r.Peek(1)
			if err != nil {
				return nil, err
			}
			if peek[0] == 'e' {
				_, _ = r.ReadByte()
				return list, nil
			}
			v, err := decodeDepth(r, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
	case 'd':
		dict := make(map[string]any)
		for {
			peek, err := r.Peek(1)
			if err != nil {
				return nil, err
			}
			if peek[0] == 'e' {
				_, _ = r.ReadByte()
				return dict, nil
			}
			kRaw, err := decodeDepth(r, depth+1)
			if err != nil {
				return nil, err
			}
			key, ok := kRaw.(string)
			if !ok {
				return nil, errors.New("bencode dict key must be string")
			}
			val, err := decodeDepth(r, depth+1)
			if err != nil {
				return nil, err
			}
			dict[key] = val
		}
	default:
		if ch < '0' || ch > '9' {
			return nil, fmt.Errorf("unexpected bencode prefix %q", ch)
		}
		_ = r.UnreadByte()
		lenStr, err := r.ReadString(':')
		if err != nil {
			return nil, err
		}
		rawLen := lenStr[:len(lenStr)-1]
		if len(rawLen) > 1 && rawLen[0] == '0' {
			return nil, fmt.Errorf("non-canonical bencode string length %q", rawLen)
		}
		n, err := strconv.Atoi(rawLen)
		if err != nil || n < 0 {
			return nil, errors.New("invalid bencode byte string length")
		}
		if n > maxStringLen {
			return nil, fmt.Errorf("bencode byte string length %d exceeds limit", n)
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf), nil
	}
}

// DecodeBytes decodes Bencode bytes into Go values.
func DecodeBytes(data []byte) (any, error) {
	return Decode(bufio.NewReader(bytes.NewReader(data)))
}

// Encode serializes canonical Bencode bytes with lexicographically sorted dictionary keys.
func Encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := encodeInto(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeInto(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case int:
		fmt.Fprintf(buf, "i%de", x)
	case int64:
		fmt.Fprintf(buf, "i%de", x)
	case string:
		fmt.Fprintf(buf, "%d:%s", len(x), x)
	case []byte:
		fmt.Fprintf(buf, "%d:", len(x))
		buf.Write(x)
	case []any:
		buf.WriteByte('l')
		for _, item := range x {
			if err := encodeInto(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte('e')
	case map[string]any:
		buf.WriteByte('d')
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(buf, "%d:%s", len(k), k)
			if err := encodeInto(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('e')
	default:
		return fmt.Errorf("unsupported bencode type %T", v)
	}
	return nil
}
