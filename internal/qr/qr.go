// Package qr encodes a short text as a QR code (ISO/IEC 18004): byte mode, error correction level M, versions 1 to 10.
package qr

import "errors"

var ErrTooLong = errors.New("qr: the text does not fit")

// Code is the square of modules without the quiet zone; true is dark.
type Code struct {
	Size    int
	modules []bool
}

func (c *Code) Dark(x, y int) bool { return c.modules[y*c.Size+x] }

type version struct {
	ecPerBlock int
	blocks     []int // data codewords of each block
	align      []int
}

// level M
var versions = []version{
	{10, []int{16}, nil},
	{16, []int{28}, []int{6, 18}},
	{26, []int{44}, []int{6, 22}},
	{18, []int{32, 32}, []int{6, 26}},
	{24, []int{43, 43}, []int{6, 30}},
	{16, []int{27, 27, 27, 27}, []int{6, 34}},
	{18, []int{31, 31, 31, 31}, []int{6, 22, 38}},
	{22, []int{38, 38, 39, 39}, []int{6, 24, 42}},
	{22, []int{36, 36, 36, 37, 37}, []int{6, 26, 46}},
	{26, []int{43, 43, 43, 43, 44}, []int{6, 28, 50}},
}

func (v version) capacity() (n int) {
	for _, b := range v.blocks {
		n += b
	}
	return n
}

// Encode picks the smallest version that holds the text.
func Encode(text string) (*Code, error) {
	for i, v := range versions {
		countBits := 8
		if i+1 >= 10 {
			countBits = 16
		}
		if 4+countBits+8*len(text) > 8*v.capacity() {
			continue
		}
		var b bits
		b.add(0b0100, 4)
		b.add(len(text), countBits)
		for j := 0; j < len(text); j++ {
			b.add(int(text[j]), 8)
		}
		return build(i+1, v, interleave(v, b.pad(v.capacity()))), nil
	}
	return nil, ErrTooLong
}

type bits struct {
	data []byte
	n    int
}

func (b *bits) add(v, width int) {
	for i := width - 1; i >= 0; i-- {
		if b.n%8 == 0 {
			b.data = append(b.data, 0)
		}
		if v>>i&1 == 1 {
			b.data[b.n/8] |= 1 << (7 - b.n%8)
		}
		b.n++
	}
}

// terminator, whole bytes, then the two pad bytes in turn
func (b *bits) pad(size int) []byte {
	b.add(0, min(4, size*8-b.n))
	b.n = len(b.data) * 8
	for p := 0; len(b.data) < size; p++ {
		b.data = append(b.data, []byte{0xEC, 0x11}[p%2])
	}
	return b.data
}

func interleave(v version, data []byte) []byte {
	var blocks, ecs [][]byte
	for _, n := range v.blocks {
		blocks = append(blocks, data[:n])
		ecs = append(ecs, errorCorrection(data[:n], v.ecPerBlock))
		data = data[n:]
	}
	var out []byte
	for i := 0; i < len(blocks[len(blocks)-1]); i++ {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := 0; i < v.ecPerBlock; i++ {
		for _, e := range ecs {
			out = append(out, e[i])
		}
	}
	return out
}

// GF(256) with x^8+x^4+x^3+x^2+1
func mul(a, b byte) byte {
	var p int
	x, y := int(a), int(b)
	for ; y > 0; y >>= 1 {
		if y&1 == 1 {
			p ^= x
		}
		if x <<= 1; x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	return byte(p)
}

// Reed-Solomon: the remainder of data·x^n by the product of (x − 2^i), i < n
func errorCorrection(data []byte, n int) []byte {
	gen := make([]byte, n) // without the leading 1, highest power first
	gen[n-1] = 1
	root := byte(1)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			gen[j] = mul(gen[j], root)
			if j+1 < n {
				gen[j] ^= gen[j+1]
			}
		}
		root = mul(root, 2)
	}
	rem := make([]byte, n)
	for _, d := range data {
		f := d ^ rem[0]
		copy(rem, rem[1:])
		rem[n-1] = 0
		for j := range rem {
			rem[j] ^= mul(gen[j], f)
		}
	}
	return rem
}

type grid struct {
	size  int
	dark  []bool
	fixed []bool // function patterns: no data and no mask there
}

func (g *grid) set(x, y int, dark bool) {
	g.dark[y*g.size+x], g.fixed[y*g.size+x] = dark, true
}

func abs(v int) int { return max(v, -v) }

func build(number int, v version, codewords []byte) *Code {
	size := 17 + 4*number
	g := &grid{size, make([]bool, size*size), make([]bool, size*size)}
	for i := 0; i < size; i++ {
		g.set(6, i, i%2 == 0)
		g.set(i, 6, i%2 == 0)
	}
	for _, c := range [][2]int{{3, 3}, {size - 4, 3}, {3, size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				if x, y := c[0]+dx, c[1]+dy; x >= 0 && x < size && y >= 0 && y < size {
					d := max(abs(dx), abs(dy))
					g.set(x, y, d != 2 && d != 4)
				}
			}
		}
	}
	last := len(v.align) - 1
	for i, cx := range v.align {
		for j, cy := range v.align {
			if i == 0 && j == 0 || i == 0 && j == last || i == last && j == 0 {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					g.set(cx+dx, cy+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	g.format(0) // reserves the place
	if number >= 7 {
		word := versionWord(number)
		for i := 0; i < 18; i++ {
			dark := word>>i&1 == 1
			g.set(size-11+i%3, i/3, dark)
			g.set(i/3, size-11+i%3, dark)
		}
	}
	g.place(codewords)
	best, bestScore := 0, 0
	for m := 0; m < 8; m++ {
		g.mask(m)
		g.format(m)
		if s := g.penalty(); m == 0 || s < bestScore {
			best, bestScore = m, s
		}
		g.mask(m)
	}
	g.mask(best)
	g.format(best)
	return &Code{size, g.dark}
}

// BCH(15,5); level M is 00
func formatWord(mask int) int {
	rem := mask << 10
	for i := 14; i >= 10; i-- {
		if rem>>i&1 == 1 {
			rem ^= 0x537 << (i - 10)
		}
	}
	return (mask<<10 | rem) ^ 0x5412
}

// BCH(18,6)
func versionWord(number int) int {
	rem := number << 12
	for i := 17; i >= 12; i-- {
		if rem>>i&1 == 1 {
			rem ^= 0x1F25 << (i - 12)
		}
	}
	return number<<12 | rem
}

func (g *grid) format(mask int) {
	word := formatWord(mask)
	bit := func(i int) bool { return word>>i&1 == 1 }
	n := g.size
	for i := 0; i <= 5; i++ {
		g.set(8, i, bit(i))
	}
	g.set(8, 7, bit(6))
	g.set(8, 8, bit(7))
	g.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		g.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		g.set(n-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		g.set(8, n-15+i, bit(i))
	}
	g.set(8, n-8, true)
}

// two columns at a time from the right, up and down in turn; the vertical timing column is skipped
func (g *grid) place(data []byte) {
	i := 0
	for right := g.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for k := 0; k < g.size; k++ {
			y := k
			if (right+1)&2 == 0 {
				y = g.size - 1 - k
			}
			for _, x := range []int{right, right - 1} {
				if g.fixed[y*g.size+x] || i >= 8*len(data) {
					continue
				}
				g.dark[y*g.size+x] = data[i/8]>>(7-i%8)&1 == 1
				i++
			}
		}
	}
}

func masked(m, x, y int) bool {
	switch m {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	}
	return ((x+y)%2+x*y%3)%2 == 0
}

func (g *grid) mask(m int) {
	for y := 0; y < g.size; y++ {
		for x := 0; x < g.size; x++ {
			if !g.fixed[y*g.size+x] && masked(m, x, y) {
				g.dark[y*g.size+x] = !g.dark[y*g.size+x]
			}
		}
	}
}

// the four rules of the standard
func (g *grid) penalty() int {
	n, score, total := g.size, 0, 0
	at := func(x, y int, turned bool) bool {
		if turned {
			x, y = y, x
		}
		return g.dark[y*n+x]
	}
	for _, turned := range []bool{false, true} {
		for y := 0; y < n; y++ {
			run, window := 0, 0
			for x := 0; x < n; x++ {
				d := at(x, y, turned)
				if x > 0 && d == at(x-1, y, turned) {
					run++
				} else {
					run = 1
				}
				if run == 5 {
					score += 3
				} else if run > 5 {
					score++
				}
				window = window << 1 & 0x7FF
				if d {
					window |= 1
				}
				if x >= 10 && (window == 0b10111010000 || window == 0b00001011101) {
					score += 40
				}
			}
		}
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			d := at(x, y, false)
			if d {
				total++
			}
			if x+1 < n && y+1 < n && d == at(x+1, y, false) && d == at(x, y+1, false) && d == at(x+1, y+1, false) {
				score += 3
			}
		}
	}
	return score + abs(total*20-n*n*10)/(n*n)*10
}
