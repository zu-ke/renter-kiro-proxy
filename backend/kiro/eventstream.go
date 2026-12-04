package kiro

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"sort"
)

const maxMessageSize = 16 * 1024 * 1024

var errTruncated = errors.New("eventstream: truncated message")

type EventMessage struct {
	Headers map[string]string
	Payload []byte
}

func encodeHeaders(h map[string]string) []byte {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	buf := make([]byte, 0, 256)
	for _, k := range keys {
		v := h[k]
		buf = append(buf, byte(len(k)))
		buf = append(buf, k...)
		buf = append(buf, 0x07)
		var l [2]byte
		binary.BigEndian.PutUint16(l[:], uint16(len(v)))
		buf = append(buf, l[:]...)
		buf = append(buf, v...)
	}
	return buf
}

func EncodeEventMessage(m EventMessage) []byte {
	headers := encodeHeaders(m.Headers)
	total := 12 + len(headers) + len(m.Payload) + 4
	buf := make([]byte, 0, total)
	var b4 [4]byte
	binary.BigEndian.PutUint32(b4[:], uint32(total))
	buf = append(buf, b4[:]...)
	binary.BigEndian.PutUint32(b4[:], uint32(len(headers)))
	buf = append(buf, b4[:]...)
	binary.BigEndian.PutUint32(b4[:], crc32.ChecksumIEEE(buf))
	buf = append(buf, b4[:]...)
	buf = append(buf, headers...)
	buf = append(buf, m.Payload...)
	binary.BigEndian.PutUint32(b4[:], crc32.ChecksumIEEE(buf))
	buf = append(buf, b4[:]...)
	return buf
}

func parseHeaders(b []byte) (map[string]string, error) {
	h := make(map[string]string)
	for len(b) > 0 {
		if len(b) < 2 {
			return nil, errTruncated
		}
		nameLen := int(b[0])
		if nameLen+1 > len(b) {
			return nil, errTruncated
		}
		name := string(b[1 : 1+nameLen])
		b = b[1+nameLen:]
		if len(b) < 1 {
			return nil, errTruncated
		}
		vt := b[0]
		b = b[1:]
		switch vt {
		case 7:
			if len(b) < 2 {
				return nil, errTruncated
			}
			vl := int(binary.BigEndian.Uint16(b[:2]))
			b = b[2:]
			if vl > len(b) {
				return nil, errTruncated
			}
			h[name] = string(b[:vl])
			b = b[vl:]
		case 5:
			if len(b) < 2 {
				return nil, errTruncated
			}
			vl := int(binary.BigEndian.Uint16(b[:2]))
			b = b[2:]
			if vl > len(b) {
				return nil, errTruncated
			}
			b = b[vl:]
		case 0, 1:
			if len(b) < 1 {
				return nil, errTruncated
			}
			b = b[1:]
		case 2:
			if len(b) < 2 {
				return nil, errTruncated
			}
			b = b[2:]
		case 3:
			if len(b) < 4 {
				return nil, errTruncated
			}
			b = b[4:]
		case 4, 6:
			if len(b) < 8 {
				return nil, errTruncated
			}
			b = b[8:]
		case 8:
			if len(b) < 16 {
				return nil, errTruncated
			}
			b = b[16:]
		default:
			return nil, fmt.Errorf("eventstream: unsupported header value type %d", vt)
		}
	}
	return h, nil
}

func ReadEventMessage(r io.Reader) (EventMessage, error) {
	var prelude [12]byte
	if _, err := io.ReadFull(r, prelude[:]); err != nil {
		return EventMessage{}, err
	}
	total := int(binary.BigEndian.Uint32(prelude[0:4]))
	hlen := int(binary.BigEndian.Uint32(prelude[4:8]))
	if total < 16 || total > maxMessageSize || hlen > total-16 {
		return EventMessage{}, fmt.Errorf("eventstream: invalid lengths total=%d headers=%d", total, hlen)
	}
	if crc32.ChecksumIEEE(prelude[0:8]) != binary.BigEndian.Uint32(prelude[8:12]) {
		return EventMessage{}, errors.New("eventstream: prelude CRC mismatch")
	}
	payloadLen := total - 16 - hlen
	rest := make([]byte, hlen+payloadLen+4)
	if _, err := io.ReadFull(r, rest); err != nil {
		return EventMessage{}, err
	}
	headerBytes := rest[:hlen]
	payload := rest[hlen : hlen+payloadLen]
	crcBytes := rest[hlen+payloadLen:]
	hsh := crc32.NewIEEE()
	hsh.Write(prelude[:])
	hsh.Write(headerBytes)
	hsh.Write(payload)
	if hsh.Sum32() != binary.BigEndian.Uint32(crcBytes) {
		return EventMessage{}, errors.New("eventstream: message CRC mismatch")
	}
	headers, err := parseHeaders(headerBytes)
	if err != nil {
		return EventMessage{}, err
	}
	return EventMessage{Headers: headers, Payload: payload}, nil
}
