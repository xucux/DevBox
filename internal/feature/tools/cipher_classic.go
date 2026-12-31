package tools

import (
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"math/bits"
)

// 本文件是标准库未提供、但常见 CTF / 老系统兼容需要的几种传统对称算法：
// RC2（RFC 2268）、RC5（RFC 2040，32 位字 12 轮）、RC6（32 位字 20 轮）、
// Rabbit 流密码（RFC 4503）。均为纯标准库实现，测试对照公开向量。

// ---------- RC2 ----------

// rc2PiTable 是 RFC 2268 的 PITABLE（π 的随机置换）。
var rc2PiTable = [256]byte{
	0xd9, 0x78, 0xf9, 0xc4, 0x19, 0xdd, 0xb5, 0xed, 0x28, 0xe9, 0xfd, 0x79, 0x4a, 0xa0, 0xd8, 0x9d,
	0xc6, 0x7e, 0x37, 0x83, 0x2b, 0x76, 0x53, 0x8e, 0x62, 0x4c, 0x64, 0x88, 0x44, 0x8b, 0xfb, 0xa2,
	0x17, 0x9a, 0x59, 0xf5, 0x87, 0xb3, 0x4f, 0x13, 0x61, 0x45, 0x6d, 0x8d, 0x09, 0x81, 0x7d, 0x32,
	0xbd, 0x8f, 0x40, 0xeb, 0x86, 0xb7, 0x7b, 0x0b, 0xf0, 0x95, 0x21, 0x22, 0x5c, 0x6b, 0x4e, 0x82,
	0x54, 0xd6, 0x65, 0x93, 0xce, 0x60, 0xb2, 0x1c, 0x73, 0x56, 0xc0, 0x14, 0xa7, 0x8c, 0xf1, 0xdc,
	0x12, 0x75, 0xca, 0x1f, 0x3b, 0xbe, 0xe4, 0xd1, 0x42, 0x3d, 0xd4, 0x30, 0xa3, 0x3c, 0xb6, 0x26,
	0x6f, 0xbf, 0x0e, 0xda, 0x46, 0x69, 0x07, 0x57, 0x27, 0xf2, 0x1d, 0x9b, 0xbc, 0x94, 0x43, 0x03,
	0xf8, 0x11, 0xc7, 0xf6, 0x90, 0xef, 0x3e, 0xe7, 0x06, 0xc3, 0xd5, 0x2f, 0xc8, 0x66, 0x1e, 0xd7,
	0x08, 0xe8, 0xea, 0xde, 0x80, 0x52, 0xee, 0xf7, 0x84, 0xaa, 0x72, 0xac, 0x35, 0x4d, 0x6a, 0x2a,
	0x96, 0x1a, 0xd2, 0x71, 0x5a, 0x15, 0x49, 0x74, 0x4b, 0x9f, 0xd0, 0x5e, 0x04, 0x18, 0xa4, 0xec,
	0xc2, 0xe0, 0x41, 0x6e, 0x0f, 0x51, 0xcb, 0xcc, 0x24, 0x91, 0xaf, 0x50, 0xa1, 0xf4, 0x70, 0x39,
	0x99, 0x7c, 0x3a, 0x85, 0x23, 0xb8, 0xb4, 0x7a, 0xfc, 0x02, 0x36, 0x5b, 0x25, 0x55, 0x97, 0x31,
	0x2d, 0x5d, 0xfa, 0x98, 0xe3, 0x8a, 0x92, 0xae, 0x05, 0xdf, 0x29, 0x10, 0x67, 0x6c, 0xba, 0xc9,
	0xd3, 0x00, 0xe6, 0xcf, 0xe1, 0x9e, 0xa8, 0x2c, 0x63, 0x16, 0x01, 0x3f, 0x58, 0xe2, 0x89, 0xa9,
	0x0d, 0x38, 0x34, 0x1b, 0xab, 0x33, 0xff, 0xb0, 0xbb, 0x48, 0x0c, 0x5f, 0xb9, 0xb1, 0xcd, 0x2e,
	0xc5, 0xf3, 0xdb, 0x47, 0xe5, 0xa5, 0x9c, 0x77, 0x0a, 0xa6, 0x20, 0x68, 0xfe, 0x7f, 0xc1, 0xad,
}

type rc2Cipher struct {
	k [64]uint16
}

// newRC2Cipher 以有效密钥位数 effectiveBits（1–1024）构造 RC2。
// 工具界面取 1024（不做有效位收缩），测试用 RFC 2268 各向量给定的有效位数。
func newRC2Cipher(key []byte, effectiveBits int) (cipher.Block, error) {
	if len(key) == 0 || len(key) > 128 {
		return nil, errors.New("rc2: key size must be 1..128 bytes")
	}
	if effectiveBits < 1 || effectiveBits > 1024 {
		return nil, errors.New("rc2: effective key bits must be 1..1024")
	}
	return &rc2Cipher{k: rc2ExpandKey(key, effectiveBits)}, nil
}

func rc2ExpandKey(key []byte, t1 int) [64]uint16 {
	var l [128]byte
	copy(l[:], key)
	t := len(key)
	t8 := (t1 + 7) / 8
	tm := byte(255 % uint(1<<(8+uint(t1)-8*uint(t8))))
	for i := t; i < 128; i++ {
		l[i] = rc2PiTable[byte(l[i-1]+l[i-t])]
	}
	l[128-t8] = rc2PiTable[l[128-t8]&tm]
	for i := 127 - t8; i >= 0; i-- {
		l[i] = rc2PiTable[l[i+1]^l[i+t8]]
	}
	var k [64]uint16
	for i := range k {
		k[i] = uint16(l[2*i]) | uint16(l[2*i+1])<<8
	}
	return k
}

func (c *rc2Cipher) BlockSize() int { return 8 }

// rc2Mix 对应 RFC 2268 的 Mix up R[i]。
func (c *rc2Cipher) mix(r *[4]uint16, i int, rot uint, j *int) {
	prev1, prev2, prev3 := r[(i+3)%4], r[(i+2)%4], r[(i+1)%4]
	v := r[i] + c.k[*j] + (prev1 & prev2) + (^prev1 & prev3)
	*j++
	r[i] = bits.RotateLeft16(v, int(rot))
}

func (c *rc2Cipher) mash(r *[4]uint16, i int) {
	r[i] += c.k[r[(i+3)%4]&63]
}

func (c *rc2Cipher) mixRound(r *[4]uint16, j *int) {
	for i, rot := range [4]uint{1, 2, 3, 5} {
		c.mix(r, i, rot, j)
	}
}

func (c *rc2Cipher) mashRound(r *[4]uint16) {
	for i := 0; i < 4; i++ {
		c.mash(r, i)
	}
}

func (c *rc2Cipher) Encrypt(dst, src []byte) {
	var r [4]uint16
	for i := range r {
		r[i] = binary.LittleEndian.Uint16(src[2*i:])
	}
	j := 0
	for range 5 {
		c.mixRound(&r, &j)
	}
	c.mashRound(&r)
	for range 6 {
		c.mixRound(&r, &j)
	}
	c.mashRound(&r)
	for range 5 {
		c.mixRound(&r, &j)
	}
	for i := range r {
		binary.LittleEndian.PutUint16(dst[2*i:], r[i])
	}
}

func (c *rc2Cipher) rmix(r *[4]uint16, i int, rot uint, j *int) {
	prev1, prev2, prev3 := r[(i+3)%4], r[(i+2)%4], r[(i+1)%4]
	v := bits.RotateLeft16(r[i], -int(rot))
	v -= c.k[*j]
	v -= prev1 & prev2
	v -= ^prev1 & prev3
	*j--
	r[i] = v
}

func (c *rc2Cipher) rmixRound(r *[4]uint16, j *int) {
	rots := [4]uint{1, 2, 3, 5}
	for i := 3; i >= 0; i-- {
		c.rmix(r, i, rots[i], j)
	}
}

func (c *rc2Cipher) rmashRound(r *[4]uint16) {
	for i := 3; i >= 0; i-- {
		r[i] -= c.k[r[(i+3)%4]&63]
	}
}

func (c *rc2Cipher) Decrypt(dst, src []byte) {
	var r [4]uint16
	for i := range r {
		r[i] = binary.LittleEndian.Uint16(src[2*i:])
	}
	j := 63
	// 逆序：5 轮混合 → 一次 mash → 6 轮混合 → 一次 mash → 5 轮混合。
	for range 5 {
		c.rmixRound(&r, &j)
	}
	c.rmashRound(&r)
	for range 6 {
		c.rmixRound(&r, &j)
	}
	c.rmashRound(&r)
	for range 5 {
		c.rmixRound(&r, &j)
	}
	for i := range r {
		binary.LittleEndian.PutUint16(dst[2*i:], r[i])
	}
}

// ---------- RC5 ----------

// rc5Cipher 是 RC5-w/r/b 在 w=32（8 字节分组）下的实现。
type rc5Cipher struct {
	r int
	s []uint32
}

const (
	rc5P32 uint32 = 0xb7e15163
	rc5Q32 uint32 = 0x9e3779b9
)

// newRC5Cipher 构造 rounds 轮的 RC5-32；密钥长度 1–255 字节。
func newRC5Cipher(key []byte, rounds int) (cipher.Block, error) {
	if len(key) == 0 || len(key) > 255 {
		return nil, errors.New("rc5: key size must be 1..255 bytes")
	}
	if rounds < 1 || rounds > 255 {
		return nil, errors.New("rc5: rounds must be 1..255")
	}
	t := 2 * (rounds + 1)
	c := max(1, (len(key)+3)/4)
	l := make([]uint32, c)
	for i, b := range key {
		l[i/4] |= uint32(b) << (8 * (i % 4))
	}
	s := make([]uint32, t)
	s[0] = rc5P32
	for i := 1; i < t; i++ {
		s[i] = s[i-1] + rc5Q32
	}
	var a, b uint32
	i, j := 0, 0
	for k := 0; k < 3*max(t, c); k++ {
		a = bits.RotateLeft32(s[i]+a+b, 3)
		s[i] = a
		b = bits.RotateLeft32(l[j]+a+b, int(a+b))
		l[j] = b
		i = (i + 1) % t
		j = (j + 1) % c
	}
	return &rc5Cipher{r: rounds, s: s}, nil
}

func (c *rc5Cipher) BlockSize() int { return 8 }

func (c *rc5Cipher) Encrypt(dst, src []byte) {
	a := binary.LittleEndian.Uint32(src[0:]) + c.s[0]
	b := binary.LittleEndian.Uint32(src[4:]) + c.s[1]
	for i := 1; i <= c.r; i++ {
		a = bits.RotateLeft32(a^b, int(b)) + c.s[2*i]
		b = bits.RotateLeft32(b^a, int(a)) + c.s[2*i+1]
	}
	binary.LittleEndian.PutUint32(dst[0:], a)
	binary.LittleEndian.PutUint32(dst[4:], b)
}

func (c *rc5Cipher) Decrypt(dst, src []byte) {
	a := binary.LittleEndian.Uint32(src[0:])
	b := binary.LittleEndian.Uint32(src[4:])
	for i := c.r; i >= 1; i-- {
		b = bits.RotateLeft32(b-c.s[2*i+1], -int(a)) ^ a
		a = bits.RotateLeft32(a-c.s[2*i], -int(b)) ^ b
	}
	b -= c.s[1]
	a -= c.s[0]
	binary.LittleEndian.PutUint32(dst[0:], a)
	binary.LittleEndian.PutUint32(dst[4:], b)
}

// ---------- RC6 ----------

// rc6Cipher 是 RC6-w/r/b 在 w=32（16 字节分组）下的实现。
type rc6Cipher struct {
	r int
	s []uint32
}

// newRC6Cipher 构造 rounds 轮的 RC6-32；密钥长度 1–255 字节。
func newRC6Cipher(key []byte, rounds int) (cipher.Block, error) {
	if len(key) == 0 || len(key) > 255 {
		return nil, errors.New("rc6: key size must be 1..255 bytes")
	}
	if rounds < 1 || rounds > 255 {
		return nil, errors.New("rc6: rounds must be 1..255")
	}
	t := 2*rounds + 4
	c := max(1, (len(key)+3)/4)
	l := make([]uint32, c)
	for i, b := range key {
		l[i/4] |= uint32(b) << (8 * (i % 4))
	}
	s := make([]uint32, t)
	s[0] = rc5P32
	for i := 1; i < t; i++ {
		s[i] = s[i-1] + rc5Q32
	}
	var a, b uint32
	i, j := 0, 0
	for k := 0; k < 3*max(t, c); k++ {
		a = bits.RotateLeft32(s[i]+a+b, 3)
		s[i] = a
		b = bits.RotateLeft32(l[j]+a+b, int(a+b))
		l[j] = b
		i = (i + 1) % t
		j = (j + 1) % c
	}
	return &rc6Cipher{r: rounds, s: s}, nil
}

func (c *rc6Cipher) BlockSize() int { return 16 }

func (c *rc6Cipher) Encrypt(dst, src []byte) {
	a := binary.LittleEndian.Uint32(src[0:])
	b := binary.LittleEndian.Uint32(src[4:]) + c.s[0]
	cc := binary.LittleEndian.Uint32(src[8:])
	d := binary.LittleEndian.Uint32(src[12:]) + c.s[1]
	for i := 1; i <= c.r; i++ {
		t := bits.RotateLeft32(b*(2*b+1), 5)
		u := bits.RotateLeft32(d*(2*d+1), 5)
		a = bits.RotateLeft32(a^t, int(u)) + c.s[2*i]
		cc = bits.RotateLeft32(cc^u, int(t)) + c.s[2*i+1]
		a, b, cc, d = b, cc, d, a
	}
	a += c.s[2*c.r+2]
	cc += c.s[2*c.r+3]
	binary.LittleEndian.PutUint32(dst[0:], a)
	binary.LittleEndian.PutUint32(dst[4:], b)
	binary.LittleEndian.PutUint32(dst[8:], cc)
	binary.LittleEndian.PutUint32(dst[12:], d)
}

func (c *rc6Cipher) Decrypt(dst, src []byte) {
	a := binary.LittleEndian.Uint32(src[0:])
	b := binary.LittleEndian.Uint32(src[4:])
	cc := binary.LittleEndian.Uint32(src[8:]) - c.s[2*c.r+3]
	d := binary.LittleEndian.Uint32(src[12:])
	a -= c.s[2*c.r+2]
	for i := c.r; i >= 1; i-- {
		a, b, cc, d = d, a, b, cc
		u := bits.RotateLeft32(d*(2*d+1), 5)
		t := bits.RotateLeft32(b*(2*b+1), 5)
		cc = bits.RotateLeft32(cc-c.s[2*i+1], -int(t)) ^ u
		a = bits.RotateLeft32(a-c.s[2*i], -int(u)) ^ t
	}
	d -= c.s[1]
	b -= c.s[0]
	binary.LittleEndian.PutUint32(dst[0:], a)
	binary.LittleEndian.PutUint32(dst[4:], b)
	binary.LittleEndian.PutUint32(dst[8:], cc)
	binary.LittleEndian.PutUint32(dst[12:], d)
}

// ---------- Rabbit ----------

// rabbitCipher 是 RFC 4503 的 Rabbit 流密码（128 位密钥，可选 64 位 IV）。
type rabbitCipher struct {
	x [8]uint32
	c [8]uint32
	b uint32
}

var rabbitA = [8]uint32{
	0x4D34D34D, 0xD34D34D3, 0x34D34D34, 0x4D34D34D,
	0xD34D34D3, 0x34D34D34, 0x4D34D34D, 0xD34D34D3,
}

// newRabbitCipher 构造 Rabbit；key 必须 16 字节，iv 为空（不启用 IV）或 8 字节。
func newRabbitCipher(key, iv []byte) (*rabbitCipher, error) {
	if len(key) != 16 {
		return nil, errors.New("rabbit: key must be 16 bytes")
	}
	if len(iv) != 0 && len(iv) != 8 {
		return nil, errors.New("rabbit: iv must be 8 bytes")
	}
	r := &rabbitCipher{}
	// 把 16 字节密钥切成 8 个 16 位子密钥 K0..K7（K0 为最后两个字节，见 RFC 4503 §2.3）。
	var k [8]uint16
	for i := 0; i < 8; i++ {
		j := 7 - i
		k[i] = uint16(key[2*j])<<8 | uint16(key[2*j+1])
	}
	for j := 0; j < 8; j++ {
		if j%2 == 0 {
			r.x[j] = uint32(k[(j+1)%8])<<16 | uint32(k[j])
			r.c[j] = uint32(k[(j+4)%8])<<16 | uint32(k[(j+5)%8])
		} else {
			r.x[j] = uint32(k[(j+5)%8])<<16 | uint32(k[(j+4)%8])
			r.c[j] = uint32(k[j])<<16 | uint32(k[(j+1)%8])
		}
	}
	for range 4 {
		r.nextState()
	}
	for j := 0; j < 8; j++ {
		r.c[j] ^= r.x[(j+4)%8]
	}
	if len(iv) == 8 {
		iv0 := binary.BigEndian.Uint16(iv[0:2])
		iv1 := binary.BigEndian.Uint16(iv[2:4])
		iv2 := binary.BigEndian.Uint16(iv[4:6])
		iv3 := binary.BigEndian.Uint16(iv[6:8])
		r.c[0] ^= uint32(iv2)<<16 | uint32(iv3)
		r.c[1] ^= uint32(iv0)<<16 | uint32(iv2)
		r.c[2] ^= uint32(iv0)<<16 | uint32(iv1)
		r.c[3] ^= uint32(iv1)<<16 | uint32(iv3)
		r.c[4] ^= uint32(iv2)<<16 | uint32(iv3)
		r.c[5] ^= uint32(iv0)<<16 | uint32(iv2)
		r.c[6] ^= uint32(iv0)<<16 | uint32(iv1)
		r.c[7] ^= uint32(iv1)<<16 | uint32(iv3)
		for range 4 {
			r.nextState()
		}
	}
	return r, nil
}

// nextState 执行一次计数器更新与下一状态函数（RFC 4503 §2.5、§2.6）。
func (r *rabbitCipher) nextState() {
	for j := 0; j < 8; j++ {
		temp := uint64(r.c[j]) + uint64(rabbitA[j]) + uint64(r.b)
		r.b = uint32(temp >> 32)
		r.c[j] = uint32(temp)
	}
	var g [8]uint32
	for j := 0; j < 8; j++ {
		sum := r.x[j] + r.c[j]
		sq := uint64(sum) * uint64(sum)
		g[j] = uint32(sq) ^ uint32(sq>>32)
	}
	var n [8]uint32
	n[0] = g[0] + bits.RotateLeft32(g[7], 16) + bits.RotateLeft32(g[6], 16)
	n[1] = g[1] + bits.RotateLeft32(g[0], 8) + g[7]
	n[2] = g[2] + bits.RotateLeft32(g[1], 16) + bits.RotateLeft32(g[0], 16)
	n[3] = g[3] + bits.RotateLeft32(g[2], 8) + g[1]
	n[4] = g[4] + bits.RotateLeft32(g[3], 16) + bits.RotateLeft32(g[2], 16)
	n[5] = g[5] + bits.RotateLeft32(g[4], 8) + g[3]
	n[6] = g[6] + bits.RotateLeft32(g[5], 16) + bits.RotateLeft32(g[4], 16)
	n[7] = g[7] + bits.RotateLeft32(g[6], 8) + g[5]
	r.x = n
}

// block 生成下一个 16 字节密钥流块（RFC 4503 §2.7，S 按大端输出）。
func (r *rabbitCipher) block() [16]byte {
	r.nextState()
	x := &r.x
	s := [8]uint16{
		uint16(x[0]) ^ uint16(x[5]>>16),
		uint16(x[0]>>16) ^ uint16(x[3]),
		uint16(x[2]) ^ uint16(x[7]>>16),
		uint16(x[2]>>16) ^ uint16(x[5]),
		uint16(x[4]) ^ uint16(x[1]>>16),
		uint16(x[4]>>16) ^ uint16(x[7]),
		uint16(x[6]) ^ uint16(x[3]>>16),
		uint16(x[6]>>16) ^ uint16(x[1]),
	}
	var out [16]byte
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint16(out[2*i:], s[7-i])
	}
	return out
}

// xorKeyStream 用 Rabbit 密钥流异或数据（加解密相同）。
func (r *rabbitCipher) xorKeyStream(dst, src []byte) {
	for off := 0; off < len(src); off += 16 {
		ks := r.block()
		n := min(16, len(src)-off)
		for i := 0; i < n; i++ {
			dst[off+i] = src[off+i] ^ ks[i]
		}
	}
}
