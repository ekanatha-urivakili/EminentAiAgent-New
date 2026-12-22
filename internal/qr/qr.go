// Package qr draws a QR code (ISO/IEC 18004) for text, in byte mode with low error correction. That is
// all a code on a screen needs, and it keeps the authenticator secret away from any outside service.
package qr

import "errors"

const maxVersion = 20

// Level L: error correction bytes per block, and number of blocks, by version.
var (
	eccPerBlock = [maxVersion + 1]int{0, 7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28}
	blockCount  = [maxVersion + 1]int{0, 1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8}
)

// ErrTooLong is returned when the text does not fit.
var ErrTooLong = errors.New("text is too long for a QR code")

type code struct {
	version, size int
	dark, fixed   [][]bool
}

// Encode returns one string per row, with '1' for a dark module and '0' for a light one. The caller
// adds the quiet zone of four modules.
func Encode(text string) ([]string, error) {
	version := 1
	for ; ; version++ {
		if version > maxVersion {
			return nil, ErrTooLong
		}
		if 4+countBits(version)+8*len(text) <= 8*dataBytes(version) {
			break
		}
	}
	c := newCode(version)
	c.drawFunctionPatterns()
	c.drawData(interleave(version, payload(version, text)))
	best, bestScore := 0, -1
	for mask := range 8 {
		c.applyMask(mask)
		c.drawFormat(mask)
		if s := c.penalty(); bestScore < 0 || s < bestScore {
			best, bestScore = mask, s
		}
		c.applyMask(mask) // the same mask again removes it
	}
	c.applyMask(best)
	c.drawFormat(best)

	rows := make([]string, c.size)
	for y := range c.size {
		row := make([]byte, c.size)
		for x := range c.size {
			row[x] = '0'
			if c.dark[y][x] {
				row[x] = '1'
			}
		}
		rows[y] = string(row)
	}
	return rows, nil
}

func countBits(version int) int {
	if version < 10 {
		return 8
	}
	return 16
}

// rawBytes is the number of bytes in the symbol, for data and error correction together.
func rawBytes(v int) int {
	n := (16*v+128)*v + 64
	if v >= 2 {
		align := v/7 + 2
		n -= (25*align-10)*align - 55
		if v >= 7 {
			n -= 36
		}
	}
	return n / 8
}

func dataBytes(v int) int { return rawBytes(v) - eccPerBlock[v]*blockCount[v] }

func payload(version int, text string) []byte {
	var bits []bool
	put := func(value, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, value>>i&1 == 1)
		}
	}
	put(4, 4) // byte mode
	put(len(text), countBits(version))
	for i := range len(text) {
		put(int(text[i]), 8)
	}
	capacity := 8 * dataBytes(version)
	put(0, min(4, capacity-len(bits)))
	put(0, (8-len(bits)%8)%8)
	for pad := 0xec; len(bits) < capacity; pad ^= 0xec ^ 0x11 {
		put(pad, 8)
	}
	out := make([]byte, len(bits)/8)
	for i, b := range bits {
		if b {
			out[i/8] |= 0x80 >> (i % 8)
		}
	}
	return out
}

// interleave splits the data into blocks, adds error correction and mixes the blocks.
func interleave(version int, data []byte) []byte {
	blocks, ecc, raw := blockCount[version], eccPerBlock[version], rawBytes(version)
	short, shortLen := blocks-raw%blocks, raw/blocks-ecc
	divisor := rsDivisor(ecc)
	datas, eccs := make([][]byte, blocks), make([][]byte, blocks)
	for i := range blocks {
		n := shortLen
		if i >= short {
			n++
		}
		datas[i], data = data[:n], data[n:]
		eccs[i] = rsRemainder(datas[i], divisor)
	}
	out := make([]byte, 0, raw)
	for i := range shortLen + 1 {
		for _, d := range datas {
			if i < len(d) {
				out = append(out, d[i])
			}
		}
	}
	for i := range ecc {
		for _, e := range eccs {
			out = append(out, e[i])
		}
	}
	return out
}

func gfMul(x, y byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ (z>>7)*0x11d
		z ^= int(y>>i&1) * int(x)
	}
	return byte(z)
}

func rsDivisor(degree int) []byte {
	out := make([]byte, degree)
	out[degree-1] = 1
	root := byte(1)
	for range degree {
		for j := range out {
			out[j] = gfMul(out[j], root)
			if j+1 < len(out) {
				out[j] ^= out[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return out
}

func rsRemainder(data, divisor []byte) []byte {
	out := make([]byte, len(divisor))
	for _, b := range data {
		factor := b ^ out[0]
		copy(out, out[1:])
		out[len(out)-1] = 0
		for i := range out {
			out[i] ^= gfMul(divisor[i], factor)
		}
	}
	return out
}

func newCode(version int) *code {
	c := &code{version: version, size: 17 + 4*version}
	c.dark, c.fixed = make([][]bool, c.size), make([][]bool, c.size)
	for i := range c.size {
		c.dark[i], c.fixed[i] = make([]bool, c.size), make([]bool, c.size)
	}
	return c
}

func (c *code) set(x, y int, dark bool) { c.dark[y][x], c.fixed[y][x] = dark, true }

func (c *code) drawFunctionPatterns() {
	for i := range c.size {
		c.set(6, i, i%2 == 0)
		c.set(i, 6, i%2 == 0)
	}
	for _, p := range [][2]int{{3, 3}, {c.size - 4, 3}, {3, c.size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				if x, y := p[0]+dx, p[1]+dy; x >= 0 && x < c.size && y >= 0 && y < c.size {
					d := max(abs(dx), abs(dy))
					c.set(x, y, d != 2 && d != 4)
				}
			}
		}
	}
	at := c.alignment()
	for i, y := range at {
		for j, x := range at {
			if i == 0 && j == 0 || i == 0 && j == len(at)-1 || i == len(at)-1 && j == 0 {
				continue // finder patterns
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					c.set(x+dx, y+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	c.drawFormat(0) // reserves the area
	if c.version >= 7 {
		rem := c.version
		for range 12 {
			rem = rem<<1 ^ (rem>>11)*0x1f25
		}
		bits := c.version<<12 | rem
		for i := range 18 {
			a, b := c.size-11+i%3, i/3
			c.set(a, b, bits>>i&1 == 1)
			c.set(b, a, bits>>i&1 == 1)
		}
	}
}

func (c *code) alignment() []int {
	if c.version == 1 {
		return nil
	}
	n := c.version/7 + 2
	step := (c.version*8 + n*3 + 5) / (n*4 - 4) * 2
	out := make([]int, n)
	out[0] = 6
	for i, pos := n-1, c.size-7; i >= 1; i, pos = i-1, pos-step {
		out[i] = pos
	}
	return out
}

func (c *code) drawFormat(mask int) {
	data := 1<<3 | mask // 1 is level L
	rem := data
	for range 10 {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	on := func(i int) bool { return bits>>i&1 == 1 }
	for i := range 6 {
		c.set(8, i, on(i))
	}
	c.set(8, 7, on(6))
	c.set(8, 8, on(7))
	c.set(7, 8, on(8))
	for i := 9; i < 15; i++ {
		c.set(14-i, 8, on(i))
	}
	for i := range 8 {
		c.set(c.size-1-i, 8, on(i))
	}
	for i := 8; i < 15; i++ {
		c.set(8, c.size-15+i, on(i))
	}
	c.set(8, c.size-8, true)
}

func (c *code) drawData(data []byte) {
	i := 0
	for right := c.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := range c.size {
			for j := range 2 {
				x, y := right-j, vert
				if (right+1)&2 == 0 {
					y = c.size - 1 - vert
				}
				if !c.fixed[y][x] && i < len(data)*8 {
					c.dark[y][x] = data[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

func (c *code) applyMask(mask int) {
	for y := range c.size {
		for x := range c.size {
			var invert bool
			switch mask {
			case 0:
				invert = (x+y)%2 == 0
			case 1:
				invert = y%2 == 0
			case 2:
				invert = x%3 == 0
			case 3:
				invert = (x+y)%3 == 0
			case 4:
				invert = (x/3+y/2)%2 == 0
			case 5:
				invert = x*y%2+x*y%3 == 0
			case 6:
				invert = (x*y%2+x*y%3)%2 == 0
			case 7:
				invert = ((x+y)%2+x*y%3)%2 == 0
			}
			if invert && !c.fixed[y][x] {
				c.dark[y][x] = !c.dark[y][x]
			}
		}
	}
}

// penalty scores a mask: long runs, solid squares and an uneven balance are hard to scan. Any mask
// gives a valid code, so the rare finder-like pattern of the standard is left out.
func (c *code) penalty() int {
	score, dark := 0, 0
	for a := range c.size {
		runX, runY := 0, 0
		for b := range c.size {
			if b > 0 && c.dark[a][b] == c.dark[a][b-1] {
				runX++
			} else {
				runX = 1
			}
			if b > 0 && c.dark[b][a] == c.dark[b-1][a] {
				runY++
			} else {
				runY = 1
			}
			for _, run := range []int{runX, runY} {
				if run == 5 {
					score += 3
				} else if run > 5 {
					score++
				}
			}
			if c.dark[a][b] {
				dark++
			}
			if a > 0 && b > 0 && c.dark[a][b] == c.dark[a-1][b] && c.dark[a][b] == c.dark[a][b-1] && c.dark[a][b] == c.dark[a-1][b-1] {
				score += 3
			}
		}
	}
	total := c.size * c.size
	return score + abs(dark*20-total*10)/total*10
}

func abs(n int) int { return max(n, -n) }
