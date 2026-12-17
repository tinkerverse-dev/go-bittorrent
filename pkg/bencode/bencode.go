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

// Decode parses one Bencode value (int64, string, []any, or map[string]any) from r.
func Decode(r *bufio.Reader) (any, error) {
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
		n, err := strconv.ParseInt(line[:len(line)-1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid bencode integer: %w", err)
		}
		return n, nil
	case 'l':
		var list []any
		for {
			peek, err := r.Peek(1)
			if err != nil {
				return nil, err
			}
			if peek[0] == 'e' {
				_, _ = r.ReadByte()
				return list, nil
			}
			v, err := Decode(r)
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
			kRaw, err := Decode(r)
			if err != nil {
				return nil, err
			}
			key, ok := kRaw.(string)
			if !ok {
				return nil, errors.New("bencode dict key must be string")
			}
			val, err := Decode(r)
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
		n, err := strconv.Atoi(lenStr[:len(lenStr)-1])
		if err != nil || n < 0 {
			return nil, errors.New("invalid bencode byte string length")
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
