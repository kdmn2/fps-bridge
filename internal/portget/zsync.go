package portget

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/md4" //nolint:staticcheck // the zsync format is defined with MD4; the whole file is checked with SHA-256
)

// A .zsync file lists a short checksum for every block of a file. Finding those blocks in an older
// copy tells which parts have to be downloaded. http://zsync.moria.org.uk/paper/
type zsync struct {
	blockSize int
	length    int64
	seq       int // consecutive blocks that must match (the short checksums prove little alone)
	weakBytes int // of the rolling checksum, 1 to 4
	sumBytes  int // of the MD4 checksum, up to 16
	weak      []uint32
	sums      []byte // sumBytes per block
}

const maxFile = 1 << 30

func parseZsync(data []byte) (*zsync, error) {
	head, body, ok := bytes.Cut(data, []byte("\n\n"))
	if !ok {
		return nil, errors.New("zsync: no end of the header")
	}
	z := &zsync{seq: 1, weakBytes: 4, sumBytes: 16}
	for _, line := range strings.Split(string(head), "\n") {
		k, v, _ := strings.Cut(line, ": ")
		var err error
		switch k {
		case "Blocksize":
			z.blockSize, err = strconv.Atoi(v)
		case "Length":
			z.length, err = strconv.ParseInt(v, 10, 64)
		case "Hash-Lengths":
			_, err = fmt.Sscanf(v, "%d,%d,%d", &z.seq, &z.weakBytes, &z.sumBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("zsync: %s: %w", k, err)
		}
	}
	if z.blockSize < 256 || z.blockSize > 1<<20 || z.blockSize&(z.blockSize-1) != 0 || z.length <= 0 || z.length > maxFile ||
		z.seq < 1 || z.seq > 2 || z.weakBytes < 1 || z.weakBytes > 4 || z.sumBytes < 3 || z.sumBytes > 16 {
		return nil, errors.New("zsync: values out of range")
	}
	n := int((z.length + int64(z.blockSize) - 1) / int64(z.blockSize))
	if len(body) != n*(z.weakBytes+z.sumBytes) {
		return nil, errors.New("zsync: checksums cut short")
	}
	z.weak = make([]uint32, n)
	z.sums = make([]byte, 0, n*z.sumBytes)
	for i := range n {
		var w [4]byte
		copy(w[4-z.weakBytes:], body)
		z.weak[i] = binary.BigEndian.Uint32(w[:])
		z.sums = append(z.sums, body[z.weakBytes:z.weakBytes+z.sumBytes]...)
		body = body[z.weakBytes+z.sumBytes:]
	}
	return z, nil
}

func (z *zsync) mask() uint32 { return uint32(1<<(8*z.weakBytes) - 1) }

// rolling is zsync's checksum of one block, which moves along by a byte cheaply.
type rolling struct{ a, b uint16 }

func roll(block []byte) (r rolling) {
	for i, c := range block {
		r.a += uint16(c)
		r.b += uint16(len(block)-i) * uint16(c)
	}
	return r
}

func (r *rolling) next(out, in byte, blockSize int) {
	r.a += uint16(in) - uint16(out)
	r.b += r.a - uint16(blockSize)*uint16(out)
}

func (r rolling) sum() uint32 { return uint32(r.a)<<16 | uint32(r.b) }

func (z *zsync) isBlock(i int, data []byte) bool {
	h := md4.New()
	h.Write(data)
	return bytes.Equal(h.Sum(nil)[:z.sumBytes], z.sums[i*z.sumBytes:(i+1)*z.sumBytes])
}

// find looks for blocks not in have anywhere in seed and hands each one found to use.
func (z *zsync) find(seed []byte, have []bool, use func(block int, data []byte) error) error {
	bs, mask := z.blockSize, z.mask()
	key := func(w0, w1 uint32) uint64 {
		if z.seq == 1 {
			return uint64(w0)
		}
		return uint64(w0)<<32 | uint64(w1)
	}
	index := map[uint64][]int32{}
	seen := make([]uint64, 1<<14) // a bit per hash, so that most places need no map lookup
	slot := func(k uint64) uint64 { return (k * 0x9E3779B97F4A7C15) >> 44 }
	n := len(z.weak)
	for i := range z.weak {
		if have[i] || i+z.seq > n {
			continue
		}
		w1 := uint32(0)
		if z.seq == 2 {
			w1 = z.weak[i+1]
		}
		k := key(z.weak[i], w1)
		index[k] = append(index[k], int32(i))
		seen[slot(k)>>6] |= 1 << (slot(k) & 63)
	}
	size := len(seed)
	seed = append(seed[:size:size], make([]byte, 3*bs)...) // the last block counts as filled up with zeros
	at := func(p int) []byte { return seed[p : p+bs] }
	take := func(i, p int) error {
		if have[i] {
			return nil
		}
		have[i] = true
		return use(i, at(p))
	}
	r0, r1 := roll(at(0)), roll(at(bs))
	for p := 0; p < size; {
		k := key(r0.sum()&mask, r1.sum()&mask)
		matched := false
		if s := slot(k); seen[s>>6]&(1<<(s&63)) != 0 {
			for _, c := range index[k] {
				i := int(c)
				if !z.isBlock(i, at(p)) || z.seq == 2 && !z.isBlock(i+1, at(p+bs)) {
					continue
				}
				matched = true
				if err := take(i, p); err != nil {
					return err
				}
				if z.seq == 2 {
					if err := take(i+1, p+bs); err != nil {
						return err
					}
				}
			}
		}
		if matched {
			p += bs
			if p < size {
				r0, r1 = r1, roll(at(p+bs))
			}
			continue
		}
		r0.next(seed[p], seed[p+bs], bs)
		r1.next(seed[p+bs], seed[p+2*bs], bs)
		p++
	}
	return nil
}

// span is a part of the file, end not included.
type span struct{ from, to int64 }

// missing are the parts to download. Parts closer together than gap become one, since a request
// takes longer than a few more bytes do.
func (z *zsync) missing(have []bool, gap int64) []span {
	var out []span
	for i, ok := range have {
		if ok {
			continue
		}
		from := int64(i) * int64(z.blockSize)
		to := min(from+int64(z.blockSize), z.length)
		if n := len(out); n > 0 && from-out[n-1].to <= gap {
			out[n-1].to = to
		} else {
			out = append(out, span{from, to})
		}
	}
	return out
}
