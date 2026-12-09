package payload

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// HeaderSize is the fixed 24-byte binary benchmark header.
	// Layout: [0:4]="DNBL", [4:12]=Seq(BE), [12:20]=SendUnixNano(BE), [20:24]=ProducerIdx(BE).
	HeaderSize = 24
	magic      = "DNBL"
)

// Header holds decoded benchmark metadata extracted from a received payload.
type Header struct {
	Seq          uint64
	SendUnixNano int64
	ProducerIdx  uint32
}

// Generator builds deterministic benchmark payloads for one sender goroutine.
// It is NOT safe for concurrent calls; each goroutine owns its own Generator.
type Generator struct {
	mode        string
	producerIdx uint32
	buf         []byte
	jsonPad     string
}

// NewGenerator constructs a payload generator for "bytes" or "json" mode.
func NewGenerator(mode string, size int, producerIdx uint32) *Generator {
	if size < HeaderSize {
		size = HeaderSize
	}

	g := &Generator{
		mode:        strings.ToLower(mode),
		producerIdx: producerIdx,
	}

	if g.mode == "json" {
		// Sample envelope ~75 bytes; pad remaining length safely.
		overhead := 76
		padLen := size - overhead
		if padLen < 0 {
			padLen = 0
		}
		g.jsonPad = strings.Repeat("x", padLen)
	} else {
		g.buf = make([]byte, size)
		copy(g.buf[0:4], magic)
		for i := HeaderSize; i < size; i++ {
			g.buf[i] = byte('a' + (i % 26))
		}
	}

	return g
}

// Build writes seq and sendUnixNano into the payload and returns the bytes to send.
// seq == 0 indicates a warmup message that should not be tracked for sequence loss.
func (g *Generator) Build(seq uint64, sendUnixNano int64) []byte {
	if g.mode == "json" {
		s := fmt.Sprintf(
			`{"seq":%d,"ts":%d,"prod":%d,"pad":%q}`,
			seq, sendUnixNano, g.producerIdx, g.jsonPad,
		)
		return []byte(s)
	}

	binary.BigEndian.PutUint64(g.buf[4:12], seq)
	binary.BigEndian.PutUint64(g.buf[12:20], uint64(sendUnixNano))
	binary.BigEndian.PutUint32(g.buf[20:24], g.producerIdx)
	return g.buf
}

type jsonEnvelope struct {
	Seq  uint64 `json:"seq"`
	Ts   int64  `json:"ts"`
	Prod uint32 `json:"prod"`
}

// Decode extracts the benchmark Header from either binary or JSON payloads.
func Decode(data []byte) (Header, bool) {
	if len(data) >= HeaderSize && bytes.Equal(data[0:4], []byte(magic)) {
		return Header{
			Seq:          binary.BigEndian.Uint64(data[4:12]),
			SendUnixNano: int64(binary.BigEndian.Uint64(data[12:20])),
			ProducerIdx:  binary.BigEndian.Uint32(data[20:24]),
		}, true
	}

	if len(data) > 0 && data[0] == '{' {
		var env jsonEnvelope
		if err := json.Unmarshal(data, &env); err == nil {
			return Header{
				Seq:          env.Seq,
				SendUnixNano: env.Ts,
				ProducerIdx:  env.Prod,
			}, true
		}
	}

	return Header{}, false
}

