package passkey

// Just enough CBOR (RFC 8949) for WebAuthn: authenticators send definite
// lengths only (CTAP2's canonical form), and no floats or tags.

import (
	"encoding/binary"
	"errors"
	"math"
)

var errCBOR = errors.New("not valid CBOR")

const maxDepth = 16

// decodeCBOR reads one value from the start of b and returns it with the
// bytes after it. Values come back as int64 (both kinds of integer), []byte,
// string, []any, map[any]any (keys int64 or string), bool or nil.
func decodeCBOR(b []byte) (v any, rest []byte, err error) {
	d := decoder{b: b}
	v, err = d.value(0)
	if err != nil {
		return nil, nil, err
	}
	return v, d.b, nil
}

type decoder struct{ b []byte }

func (d *decoder) head() (major byte, arg uint64, err error) {
	if len(d.b) == 0 {
		return 0, 0, errCBOR
	}
	major, info := d.b[0]>>5, d.b[0]&0x1f
	d.b = d.b[1:]
	var n int
	switch {
	case info < 24:
		return major, uint64(info), nil
	case info == 24:
		n = 1
	case info == 25:
		n = 2
	case info == 26:
		n = 4
	case info == 27:
		n = 8
	default: // indefinite lengths and reserved values
		return 0, 0, errCBOR
	}
	if len(d.b) < n {
		return 0, 0, errCBOR
	}
	switch n {
	case 1:
		arg = uint64(d.b[0])
	case 2:
		arg = uint64(binary.BigEndian.Uint16(d.b))
	case 4:
		arg = uint64(binary.BigEndian.Uint32(d.b))
	case 8:
		arg = binary.BigEndian.Uint64(d.b)
	}
	d.b = d.b[n:]
	return major, arg, nil
}

func (d *decoder) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, errCBOR
	}
	major, arg, err := d.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > math.MaxInt64 {
			return nil, errCBOR
		}
		return int64(arg), nil
	case 1:
		if arg > math.MaxInt64 {
			return nil, errCBOR
		}
		return -1 - int64(arg), nil
	case 2, 3:
		if arg > uint64(len(d.b)) {
			return nil, errCBOR
		}
		s := d.b[:arg:arg]
		d.b = d.b[arg:]
		if major == 3 {
			return string(s), nil
		}
		return s, nil
	case 4:
		if arg > uint64(len(d.b)) { // each item takes at least a byte
			return nil, errCBOR
		}
		list := make([]any, 0, arg)
		for range arg {
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	case 5:
		if arg > uint64(len(d.b))/2 {
			return nil, errCBOR
		}
		m := make(map[any]any, arg)
		for range arg {
			k, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case int64, string:
			default:
				return nil, errCBOR
			}
			if _, dup := m[k]; dup {
				return nil, errCBOR
			}
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		return m, nil
	case 7:
		switch arg {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		}
	}
	return nil, errCBOR // tags, floats and the rest
}
