package douyin

import "encoding/binary"

var sm3IV = [8]uint32{
	0x7380166f, 0x4914b2b9, 0x172442d7, 0xda8a0600,
	0xa96f30bc, 0x163138aa, 0xe38dee4d, 0xb0fb0e4e,
}

// sm3Sum computes the SM3 hash (GB/T 32905-2016).
func sm3Sum(msg []byte) []byte {
	h := sm3IV
	n := len(msg)
	buf := make([]byte, 0, n+72)
	buf = append(buf, msg...)
	buf = append(buf, 0x80)
	for (len(buf)+8)%64 != 0 {
		buf = append(buf, 0)
	}
	var lb [8]byte
	binary.BigEndian.PutUint64(lb[:], uint64(n)*8)
	buf = append(buf, lb[:]...)
	for i := 0; i < len(buf); i += 64 {
		sm3Block(&h, buf[i:i+64])
	}
	out := make([]byte, 32)
	for i, v := range h {
		binary.BigEndian.PutUint32(out[i*4:], v)
	}
	return out
}

func sm3Rotl(x uint32, n uint) uint32 {
	return (x << n) | (x >> (32 - n))
}

func sm3P0(x uint32) uint32 { return x ^ sm3Rotl(x, 9) ^ sm3Rotl(x, 17) }
func sm3P1(x uint32) uint32 { return x ^ sm3Rotl(x, 15) ^ sm3Rotl(x, 23) }

func sm3FF(j int, x, y, z uint32) uint32 {
	if j < 16 {
		return x ^ y ^ z
	}
	return (x & y) | (x & z) | (y & z)
}

func sm3GG(j int, x, y, z uint32) uint32 {
	if j < 16 {
		return x ^ y ^ z
	}
	return (x & y) | (^x & z)
}

func sm3T(j int) uint32 {
	if j < 16 {
		return 0x79cc4519
	}
	return 0x7a879d8a
}

func sm3Block(h *[8]uint32, p []byte) {
	var w [68]uint32
	var w1 [64]uint32
	for i := 0; i < 16; i++ {
		w[i] = binary.BigEndian.Uint32(p[i*4:])
	}
	for j := 16; j < 68; j++ {
		w[j] = sm3P1(w[j-16]^w[j-9]^sm3Rotl(w[j-3], 15)) ^ sm3Rotl(w[j-13], 7) ^ w[j-6]
	}
	for j := 0; j < 64; j++ {
		w1[j] = w[j] ^ w[j+4]
	}
	a, b, c, d, e, f, g, hh := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7]
	for j := 0; j < 64; j++ {
		ss1 := sm3Rotl(sm3Rotl(a, 12)+e+sm3Rotl(sm3T(j), uint(j%32)), 7)
		ss2 := ss1 ^ sm3Rotl(a, 12)
		tt1 := sm3FF(j, a, b, c) + d + ss2 + w1[j]
		tt2 := sm3GG(j, e, f, g) + hh + ss1 + w[j]
		d = c
		c = sm3Rotl(b, 9)
		b = a
		a = tt1
		hh = g
		g = sm3Rotl(f, 19)
		f = e
		e = sm3P0(tt2)
	}
	h[0] ^= a
	h[1] ^= b
	h[2] ^= c
	h[3] ^= d
	h[4] ^= e
	h[5] ^= f
	h[6] ^= g
	h[7] ^= hh
}
