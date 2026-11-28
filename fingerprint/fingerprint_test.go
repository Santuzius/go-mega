package fingerprint

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

// The expected values come from MEGA's SDK tests (tests/unit/FileFingerprint_test.cpp, FileFingerprint_CRC_test.cpp), which give the CRC as four int32 read on a little-endian machine, or as the base64 of its 16 bytes.

func lanes32(values ...int32) CRC {
	var crc CRC
	for i, v := range values {
		binary.LittleEndian.PutUint32(crc[i*4:], uint32(v))
	}
	return crc
}

func counting(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i)
	}
	return data
}

// xorshift fills like the SDK's fillDeterministic.
func xorshift(size int) []byte {
	data := make([]byte, size)
	x := uint32(0xA5A5A5A5)
	for i := range data {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		data[i] = byte(x)
	}
	return data
}

func crcOf(t *testing.T, data []byte) CRC {
	t.Helper()
	crc, err := Of(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return crc
}

func TestTinyFileIsItsBytes(t *testing.T) {
	if got, want := crcOf(t, []byte{3, 4, 5, 6}), lanes32(100992003, 0, 0, 0); got != want {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestSmallFileHasOneCRCPerQuarter(t *testing.T) {
	if got, want := crcOf(t, counting(100)), lanes32(215253208, 661795201, 937191950, 562141813); got != want {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestLargeFileIsSampled(t *testing.T) {
	if got, want := crcOf(t, counting(20000)), lanes32(-1424885571, 1204627086, 1194313128, -177560448); got != want {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestEmptyFile(t *testing.T) {
	if got := crcOf(t, nil); got != (CRC{}) {
		t.Fatalf("got %x", got)
	}
}

func TestFilesOverTheOverflowSizeHaveALegacyVariant(t *testing.T) {
	const mib = 1 << 20
	for _, c := range []struct {
		size      int
		good, bug string
	}{
		{40 * mib, "6iqpUy7DdAKx5NIRg31i_g", "6iqpUy7DdAKx5NIRGX1AAA"},
		{52 * mib, "7SMVr_-v9_H7MDsN9yuVGA", "7SMVr_-v9_Gk00B4SWd30g"},
		{88 * mib, "3hhTVPVhwzudmjN1odbO6w", "3hhTVIMatxXS_18ZkPyITg"},
	} {
		data := xorshift(c.size)
		r := bytes.NewReader(data)
		good := crcOf(t, data)
		if got := base64.RawURLEncoding.EncodeToString(good[:]); got != c.good {
			t.Errorf("%d MiB: got %s, want %s", c.size/mib, got, c.good)
		}
		legacy, differs, err := Legacy(r, int64(c.size))
		if err != nil || !differs {
			t.Fatalf("%d MiB: legacy %v, %v", c.size/mib, differs, err)
		}
		if got := base64.RawURLEncoding.EncodeToString(legacy[:]); got != c.bug {
			t.Errorf("%d MiB legacy: got %s, want %s", c.size/mib, got, c.bug)
		}
	}
}

func TestSmallerFilesHaveNoLegacyVariant(t *testing.T) {
	data := counting(int(legacyMinLen) - 1)
	if _, differs, _ := Legacy(bytes.NewReader(data), int64(len(data))); differs {
		t.Fatal("a legacy variant below the overflow size")
	}
}

func TestSamplerMatchesOfWithPiecesInAnyOrder(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, size := range []int{0, 5, 16, 17, 100, 8192, 8193, 20000, 1 << 20} {
		data := xorshift(size)
		want := crcOf(t, data)

		// Cut into pieces, pass them shuffled and pass some twice, as retried chunks.
		type piece struct{ at, end int }
		var pieces []piece
		for at := 0; at < size; {
			end := min(size, at+1+rng.IntN(5000))
			pieces = append(pieces, piece{at, end})
			at = end
		}
		rng.Shuffle(len(pieces), func(i, j int) { pieces[i], pieces[j] = pieces[j], pieces[i] })
		s := NewSampler(int64(size))
		for i, p := range pieces {
			s.Add(int64(p.at), data[p.at:p.end])
			if i%3 == 0 {
				s.Add(int64(p.at), data[p.at:p.end])
			}
		}
		got, ok := s.Sum()
		if !ok || got != want {
			t.Errorf("size %d: got %x, %v; want %x", size, got, ok, want)
		}
	}
}

func TestSamplerWithAPieceMissingHasNoSum(t *testing.T) {
	for _, size := range []int{100, 20000} {
		data := counting(size)
		s := NewSampler(int64(size))
		s.Add(0, data[:size-1])
		if _, ok := s.Sum(); ok {
			t.Errorf("size %d: a sum without the last byte", size)
		}
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	crc := lanes32(3, 4, 5, 6)
	for _, mtime := range []int64{0, 2, 1758182032, 1 << 40} {
		got, gotTime, err := Decode(Encode(crc, mtime))
		if err != nil || got != crc || gotTime != mtime {
			t.Errorf("mtime %d: got %x, %d, %v", mtime, got, gotTime, err)
		}
	}
}

func TestEncodeMatchesMEGAsLayout(t *testing.T) {
	// 16 CRC bytes, then length 2 and 0x0102 little-endian.
	raw := append(make([]byte, 16), 2, 0x02, 0x01)
	if got, want := Encode(CRC{}, 0x0102), base64.RawURLEncoding.EncodeToString(raw); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestDecodeTakesTheStandardAlphabet(t *testing.T) {
	crc := CRC{0xfb, 0xff, 0xbf}
	std := base64.StdEncoding.EncodeToString(append(crc[:], 1, 7))
	got, mtime, err := Decode(std)
	if err != nil || got != crc || mtime != 7 {
		t.Fatalf("got %x, %d, %v", got, mtime, err)
	}
}

func TestDecodeRejectsMalformed(t *testing.T) {
	for _, attr := range []string{"", "AAAA", base64.RawURLEncoding.EncodeToString(append(make([]byte, 16), 9)), "!!!"} {
		if _, _, err := Decode(attr); err == nil {
			t.Errorf("%q decoded", attr)
		}
	}
}
