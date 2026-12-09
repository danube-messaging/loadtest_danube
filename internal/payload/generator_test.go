package payload

import "testing"

func TestBinaryRoundTrip(t *testing.T) {
	gen := NewGenerator("bytes", 512, 7)
	raw := gen.Build(42, 1700000000123456789)
	if len(raw) != 512 {
		t.Fatalf("expected 512 bytes, got %d", len(raw))
	}
	hdr, ok := Decode(raw)
	if !ok {
		t.Fatal("expected binary decode to succeed")
	}
	if hdr.Seq != 42 || hdr.SendUnixNano != 1700000000123456789 || hdr.ProducerIdx != 7 {
		t.Fatalf("unexpected decoded header: %+v", hdr)
	}
}

func TestJSONRoundTrip(t *testing.T) {
	gen := NewGenerator("json", 256, 3)
	raw := gen.Build(99, 1700000000999000111)
	if len(raw) < 200 || len(raw) > 300 {
		t.Fatalf("unexpected json size: %d", len(raw))
	}
	hdr, ok := Decode(raw)
	if !ok {
		t.Fatal("expected json decode to succeed")
	}
	if hdr.Seq != 99 || hdr.SendUnixNano != 1700000000999000111 || hdr.ProducerIdx != 3 {
		t.Fatalf("unexpected decoded header: %+v", hdr)
	}
}

