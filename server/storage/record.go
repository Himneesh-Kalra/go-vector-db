package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// Logs and snapshots start with fileMagic, whose last byte is the format version.
// Records follow, each one:
//
//	payload length | CRC of the length | CRC of the payload | payload
//
// The three header fields are 4 bytes. All integers are little-endian.
const (
	fileMagic        = "VECDBLG\x01"
	recordHeaderSize = 12
	maxPayload       = 1 << 30

	opPut    = 1
	opDelete = 2
)

var (
	crcTable = crc32.MakeTable(crc32.Castagnoli)

	errCorrupt = errors.New("corrupt file")
)

// op is one decoded record: vectors to store or IDs to delete.
type op struct {
	puts    []models.Vector
	deletes []string
}

func (o op) applyTo(vectors map[string]models.Vector) {
	for _, vec := range o.puts {
		vectors[vec.ID] = vec
	}
	for _, id := range o.deletes {
		delete(vectors, id)
	}
}

func appendString(b []byte, s string) []byte {
	b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

func appendVector(b []byte, vec models.Vector) []byte {
	b = appendString(b, vec.ID)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(vec.Values)))
	for _, v := range vec.Values {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(vec.Meta)))
	for k, v := range vec.Meta {
		b = appendString(b, k)
		b = appendString(b, v)
	}
	return b
}

func encodePut(vecs []models.Vector) []byte {
	b := binary.LittleEndian.AppendUint32([]byte{opPut}, uint32(len(vecs)))
	for _, vec := range vecs {
		b = appendVector(b, vec)
	}
	return b
}

func encodeDelete(ids []string) []byte {
	b := binary.LittleEndian.AppendUint32([]byte{opDelete}, uint32(len(ids)))
	for _, id := range ids {
		b = appendString(b, id)
	}
	return b
}

// frame puts the record header in front of payload.
func frame(payload []byte) []byte {
	b := make([]byte, recordHeaderSize, recordHeaderSize+len(payload))
	binary.LittleEndian.PutUint32(b, uint32(len(payload)))
	binary.LittleEndian.PutUint32(b[4:], crc32.Checksum(b[:4], crcTable))
	binary.LittleEndian.PutUint32(b[8:], crc32.Checksum(payload, crcTable))
	return append(b, payload...)
}

// payloadReader takes fields off the front of a payload. After the first field
// that does not fit, failed is set and every read returns a zero value.
type payloadReader struct {
	b      []byte
	failed bool
}

func (r *payloadReader) take(n int) []byte {
	if r.failed || n > len(r.b) {
		r.failed = true
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

// count reads the number of items that follow, each at least minSize bytes long.
func (r *payloadReader) count(minSize int) int {
	b := r.take(4)
	if b == nil {
		return 0
	}
	n := int(binary.LittleEndian.Uint32(b))
	if n > len(r.b)/minSize {
		r.failed = true
		return 0
	}
	return n
}

func (r *payloadReader) string() string { return string(r.take(r.count(1))) }

func (r *payloadReader) vector() models.Vector {
	vec := models.Vector{ID: r.string()}
	vec.Values = make([]float32, r.count(4))
	raw := r.take(4 * len(vec.Values))
	if r.failed {
		return vec
	}
	for i := range vec.Values {
		vec.Values[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	if n := r.count(8); n > 0 {
		vec.Meta = make(map[string]string, n)
		for i := 0; i < n; i++ {
			k := r.string()
			vec.Meta[k] = r.string()
		}
	}
	return vec
}

func decode(payload []byte) (op, error) {
	r := &payloadReader{b: payload}
	var o op
	kind := r.take(1)
	switch {
	case r.failed:
	case kind[0] == opPut:
		o.puts = make([]models.Vector, r.count(12))
		for i := range o.puts {
			o.puts[i] = r.vector()
		}
	case kind[0] == opDelete:
		o.deletes = make([]string, r.count(4))
		for i := range o.deletes {
			o.deletes[i] = r.string()
		}
	default:
		return op{}, fmt.Errorf("%w: unknown operation %d", errCorrupt, kind[0])
	}
	if r.failed || len(r.b) != 0 {
		return op{}, fmt.Errorf("%w: malformed record", errCorrupt)
	}
	return o, nil
}

// scan reads a file of the given size and passes each record to apply. It returns
// where the last good record ends. torn reports that what follows is a record
// whose write never finished. Any other damage is an error.
func scan(r io.Reader, size int64, apply func(op)) (end int64, torn bool, err error) {
	magic := make([]byte, min(size, int64(len(fileMagic))))
	if _, err := io.ReadFull(r, magic); err != nil {
		return 0, false, err
	}
	if len(magic) < len(fileMagic) {
		if string(magic) == fileMagic[:len(magic)] || allZero(magic) {
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("%w: not a VecDB file", errCorrupt)
	}
	if string(magic) != fileMagic {
		if allZero(magic) {
			zero, err := restIsZero(r)
			if zero || err != nil {
				return 0, zero, err
			}
		}
		return 0, false, fmt.Errorf("%w: not a VecDB file, or a newer format", errCorrupt)
	}

	header := make([]byte, recordHeaderSize)
	for end = int64(len(fileMagic)); end < size; {
		left := size - end - recordHeaderSize
		if left < 0 {
			return end, true, nil
		}
		if _, err := io.ReadFull(r, header); err != nil {
			return end, false, err
		}
		if crc32.Checksum(header[:4], crcTable) != binary.LittleEndian.Uint32(header[4:]) {
			if allZero(header) {
				zero, err := restIsZero(r)
				if zero || err != nil {
					return end, zero, err
				}
			}
			return end, false, fmt.Errorf("%w: bad record at byte %d", errCorrupt, end)
		}
		length := int64(binary.LittleEndian.Uint32(header))
		if length > left {
			return end, true, nil
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(r, payload); err != nil {
			return end, false, err
		}
		if crc32.Checksum(payload, crcTable) != binary.LittleEndian.Uint32(header[8:]) {
			if length == left {
				return end, true, nil
			}
			return end, false, fmt.Errorf("%w: bad record at byte %d", errCorrupt, end)
		}
		o, err := decode(payload)
		if err != nil {
			return end, false, fmt.Errorf("record at byte %d: %w", end, err)
		}
		apply(o)
		end += recordHeaderSize + length
	}
	return end, false, nil
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func restIsZero(r io.Reader) (bool, error) {
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		if !allZero(buf[:n]) {
			return false, nil
		}
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
}
