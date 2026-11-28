// Package fingerprint computes MEGA's file fingerprint, the node attribute "c" that MEGA's apps write on every file: four CRC32 values over the file's content (16 bytes) and its modification time. Comparing the CRC part tells whether a local file and a MEGA file hold the same content; the modification time is the only one MEGA keeps.
//
// The CRC part:
//   - Files up to 16 bytes: the bytes themselves, padded with zeros.
//   - Files up to 8192 bytes: one CRC32 over each quarter of the file.
//   - Larger files are sampled: each of the four CRC32 values covers 32 windows of 64 bytes, window k (0…127 over all four) at offset (size − 64) · k / 127.
//
// Each CRC32 (IEEE) is stored in network byte order. The stored attribute is the 16 bytes followed by the modification time in seconds, as one length byte and that many bytes in little-endian order, all in MEGA's base64 (URL alphabet, no padding).
//
// MEGA's SDK computed the window offsets with 32-bit arithmetic until January 2026, which overflows for files over about 33.8 MB; files uploaded before then carry that variant ([Legacy]).
//
// Source: MEGA SDK, src/filefingerprint.cpp, src/serialize64.cpp, src/base64.cpp and src/utils.cpp (legacySparseOffset32Bug), https://github.com/meganz/sdk (BSD-2-Clause).
package fingerprint

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"strings"
)

const (
	lanes        = 4
	maxFull      = 8192
	windowBytes  = 64
	windowsLane  = maxFull / (windowBytes * lanes) // 32
	windows      = lanes * windowsLane             // 128
	sparseDenom  = windows - 1                     // 127
	legacyMinLen = int64(^uint32(0))/sparseDenom + windowBytes
)

// CRC is the content part of a fingerprint: four CRC32 values in network byte order, or a tiny file's bytes.
type CRC [16]byte

// Of returns the CRC of the `size` bytes `r` holds.
func Of(r io.ReaderAt, size int64) (CRC, error) {
	return of(r, size, offset)
}

// Legacy returns the CRC that MEGA's SDK computed before January 2026 for the `size` bytes `r` holds, and whether it differs from [Of]'s: only files over about 33.8 MB can differ.
func Legacy(r io.ReaderAt, size int64) (CRC, bool, error) {
	if size < legacyMinLen {
		return CRC{}, false, nil
	}
	crc, err := of(r, size, legacyOffset)
	return crc, err == nil, err
}

func of(r io.ReaderAt, size int64, at func(size int64, k int) int64) (CRC, error) {
	if size <= maxFull {
		buf := make([]byte, size)
		if _, err := r.ReadAt(buf, 0); err != nil && !(errors.Is(err, io.EOF) && size == 0) {
			return CRC{}, err
		}
		return small(buf), nil
	}
	var crc CRC
	window := make([]byte, windowBytes)
	for lane := 0; lane < lanes; lane++ {
		h := crc32.NewIEEE()
		for j := 0; j < windowsLane; j++ {
			if _, err := r.ReadAt(window, at(size, lane*windowsLane+j)); err != nil {
				return CRC{}, err
			}
			h.Write(window)
		}
		binary.BigEndian.PutUint32(crc[lane*4:], h.Sum32())
	}
	return crc, nil
}

// small returns the CRC of a file of at most 8192 bytes, given whole.
func small(data []byte) CRC {
	var crc CRC
	if len(data) <= len(crc) {
		copy(crc[:], data)
		return crc
	}
	size := len(data)
	for lane := 0; lane < lanes; lane++ {
		quarter := data[lane*size/lanes : (lane+1)*size/lanes]
		binary.BigEndian.PutUint32(crc[lane*4:], crc32.ChecksumIEEE(quarter))
	}
	return crc
}

// offset is where window k (0…127) of a file of `size` bytes starts.
func offset(size int64, k int) int64 {
	last := uint64(size - windowBytes)
	at := last * uint64(k) / sparseDenom
	return int64(min(at, last))
}

// legacyOffset is [offset] as MEGA's SDK computed it before January 2026: with the size cut to 32 bits and the product wrapping at 2³².
func legacyOffset(size int64, k int) int64 {
	last := uint64(size - windowBytes)
	at := uint64((uint32(size) - windowBytes) * uint32(k) / sparseDenom)
	return int64(min(at, last))
}

// Sampler collects the CRC of a file from its content as it passes in pieces, in any order, so an upload computes it without reading the file twice.
type Sampler struct {
	size    int64
	whole   []byte          // files up to 8192 bytes
	windows [windows][]byte // larger files: the 128 sampled windows
	filled  [windows]uint64 // bit i: byte i of the window seen
	seen    []bool          // bytes of a small file seen
}

// NewSampler returns a [Sampler] for a file of `size` bytes.
func NewSampler(size int64) *Sampler {
	s := &Sampler{size: size}
	if size <= maxFull {
		s.whole = make([]byte, size)
		s.seen = make([]bool, size)
		return s
	}
	for k := range s.windows {
		s.windows[k] = make([]byte, windowBytes)
	}
	return s
}

// Add takes the piece `data` found at offset `at` of the file. A piece may come again, as when an upload retries it.
func (s *Sampler) Add(at int64, data []byte) {
	end := at + int64(len(data))
	if s.whole != nil || s.size == 0 {
		if at < s.size {
			n := copy(s.whole[at:], data)
			for i := range n {
				s.seen[at+int64(i)] = true
			}
		}
		return
	}
	for k := range s.windows {
		start := offset(s.size, k)
		from, to := max(start, at), min(start+windowBytes, end)
		if from < to {
			copy(s.windows[k][from-start:to-start], data[from-at:to-at])
			for i := from - start; i < to-start; i++ {
				s.filled[k] |= 1 << i
			}
		}
	}
}

// Sum returns the CRC, or false when not every byte it covers has passed.
func (s *Sampler) Sum() (CRC, bool) {
	if s.size <= maxFull {
		for _, ok := range s.seen {
			if !ok {
				return CRC{}, false
			}
		}
		return small(s.whole), true
	}
	var crc CRC
	for lane := 0; lane < lanes; lane++ {
		h := crc32.NewIEEE()
		for j := 0; j < windowsLane; j++ {
			k := lane*windowsLane + j
			if s.filled[k] != ^uint64(0) {
				return CRC{}, false
			}
			h.Write(s.windows[k])
		}
		binary.BigEndian.PutUint32(crc[lane*4:], h.Sum32())
	}
	return crc, true
}

// Encode returns the attribute "c" for content `crc` and modification time `mtime` in seconds since 1970.
func Encode(crc CRC, mtime int64) string {
	buf := append([]byte{}, crc[:]...)
	var t [9]byte
	n := 0
	for v := uint64(mtime); v != 0; v >>= 8 {
		n++
		t[n] = byte(v)
	}
	t[0] = byte(n)
	buf = append(buf, t[:n+1]...)
	return base64.RawURLEncoding.EncodeToString(buf)
}

// ErrMalformed is returned for an attribute "c" that is not a fingerprint.
var ErrMalformed = errors.New("malformed MEGA fingerprint")

// Decode returns the content and the modification time stored in attribute "c". Like MEGA's SDK it also takes the standard base64 alphabet and padding.
func Decode(attr string) (CRC, int64, error) {
	attr = strings.TrimRight(attr, "=")
	attr = strings.NewReplacer("+", "-", "/", "_").Replace(attr)
	buf, err := base64.RawURLEncoding.DecodeString(attr)
	var crc CRC
	if err != nil || len(buf) < len(crc)+1 {
		return crc, 0, ErrMalformed
	}
	copy(crc[:], buf)
	t := buf[len(crc):]
	n := int(t[0])
	if n > 8 || n >= len(t) {
		return crc, 0, ErrMalformed
	}
	var mtime uint64
	for i := n; i >= 1; i-- {
		mtime = mtime<<8 | uint64(t[i])
	}
	return crc, int64(mtime), nil
}
