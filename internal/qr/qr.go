// Package qr encodes short strings into QR codes (byte mode, level M, versions 1-9, up to 180 bytes).
package qr

import (
	"strings"

	"github.com/NickAwrist/music-hub/internal/fault"
)

// layout describes one version at level M: error correction bytes per block and
// the data bytes in each block.
type layout struct {
	correction int
	blocks     []int
	alignment  []int
}

var layouts = []layout{
	{10, []int{16}, nil},
	{16, []int{28}, []int{6, 18}},
	{26, []int{44}, []int{6, 22}},
	{18, []int{32, 32}, []int{6, 26}},
	{24, []int{43, 43}, []int{6, 30}},
	{16, []int{27, 27, 27, 27}, []int{6, 34}},
	{18, []int{31, 31, 31, 31}, []int{6, 22, 38}},
	{22, []int{38, 38, 39, 39}, []int{6, 24, 42}},
	{22, []int{36, 36, 36, 37, 37}, []int{6, 26, 46}},
}

func (l layout) capacity() int {
	n := 0
	for _, b := range l.blocks {
		n += b
	}
	return n
}

// Code is a square matrix of QR modules where true is dark.
type Code [][]bool

// Encode returns the smallest level-M QR code holding text.
func Encode(text string) (Code, error) {
	for i, l := range layouts {
		if len(text)+2 <= l.capacity() { // 4-bit mode, 8-bit length, 4-bit terminator.
			best, lowest := Code(nil), 0
			for mask := range masks {
				c := draw(i+1, l, interleave(l, dataBytes(text, l.capacity())), mask)
				if p := penalty(c); best == nil || p < lowest {
					best, lowest = c, p
				}
			}
			return best, nil
		}
	}
	return nil, fault.New(fault.Internal, "qr.encode", "The link is too long for a QR code.")
}

// String renders c for terminals using half-block characters, a 4-module quiet zone,
// and explicit black-on-white ANSI colors.
func (c Code) String() string {
	const quiet = 4
	dark := func(row, col int) bool {
		row, col = row-quiet, col-quiet
		return row >= 0 && col >= 0 && row < len(c) && col < len(c) && c[row][col]
	}
	var b strings.Builder
	size := len(c) + 2*quiet
	for row := 0; row < size; row += 2 {
		b.WriteString("\x1b[30;107m")
		for col := range size {
			switch top, bottom := dark(row, col), dark(row+1, col); {
			case top && bottom:
				b.WriteRune('█')
			case top:
				b.WriteRune('▀')
			case bottom:
				b.WriteRune('▄')
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}

func dataBytes(text string, capacity int) []byte {
	out := make([]byte, 0, capacity)
	carry := byte(0b0100) // Byte mode indicator.
	for _, b := range append([]byte{byte(len(text))}, text...) {
		out = append(out, carry<<4|b>>4)
		carry = b & 0x0f
	}
	out = append(out, carry<<4)
	for pad := byte(0xec); len(out) < capacity; pad ^= 0xec ^ 0x11 {
		out = append(out, pad)
	}
	return out
}

func interleave(l layout, data []byte) []byte {
	var blocks, corrections [][]byte
	for _, n := range l.blocks {
		blocks = append(blocks, data[:n])
		corrections = append(corrections, correct(data[:n], l.correction))
		data = data[n:]
	}
	var out []byte
	for _, group := range [][][]byte{blocks, corrections} {
		for i := range len(group[len(group)-1]) {
			for _, block := range group {
				if i < len(block) {
					out = append(out, block[i])
				}
			}
		}
	}
	return out
}

// multiply computes a*b in GF(256) with primitive polynomial 0x11d.
func multiply(a, b byte) byte {
	product := 0
	for x, y := int(a), int(b); y > 0; y >>= 1 {
		if y&1 != 0 {
			product ^= x
		}
		if x <<= 1; x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	return byte(product)
}

// correct returns n Reed-Solomon error-correction bytes for data.
func correct(data []byte, n int) []byte {
	generator := make([]byte, n) // Omits the implicit leading 1 term.
	generator[n-1] = 1
	root := byte(1)
	for range n {
		for i := range generator {
			generator[i] = multiply(generator[i], root)
			if i+1 < n {
				generator[i] ^= generator[i+1]
			}
		}
		root = multiply(root, 2)
	}
	remainder := make([]byte, n)
	for _, b := range data {
		factor := b ^ remainder[0]
		copy(remainder, remainder[1:])
		remainder[n-1] = 0
		for i, g := range generator {
			remainder[i] ^= multiply(g, factor)
		}
	}
	return remainder
}

var masks = []func(row, col int) bool{
	func(r, c int) bool { return (r+c)%2 == 0 },
	func(r, _ int) bool { return r%2 == 0 },
	func(_, c int) bool { return c%3 == 0 },
	func(r, c int) bool { return (r+c)%3 == 0 },
	func(r, c int) bool { return (r/2+c/3)%2 == 0 },
	func(r, c int) bool { return r*c%2+r*c%3 == 0 },
	func(r, c int) bool { return (r*c%2+r*c%3)%2 == 0 },
	func(r, c int) bool { return ((r+c)%2+r*c%3)%2 == 0 },
}

func remainder(value, generator, bits int) int {
	r := value << bits
	for i := 31; i >= bits; i-- {
		if r&(1<<i) != 0 {
			r ^= generator << (i - bits)
		}
	}
	return r
}

// formatBits encodes level M (00) and mask with BCH error correction.
func formatBits(mask int) int { return (mask<<10 | remainder(mask, 0x537, 10)) ^ 0x5412 }

func versionBits(version int) int { return version<<12 | remainder(version, 0x1f25, 12) }

func draw(version int, l layout, data []byte, mask int) Code {
	size := 17 + 4*version
	code, fixed := make(Code, size), make(Code, size)
	for i := range code {
		code[i], fixed[i] = make([]bool, size), make([]bool, size)
	}
	set := func(row, col int, dark bool) {
		if row >= 0 && col >= 0 && row < size && col < size {
			code[row][col], fixed[row][col] = dark, true
		}
	}
	// Timing lines, then what is drawn over them.
	for i := range size {
		set(6, i, i%2 == 0)
		set(i, 6, i%2 == 0)
	}
	ring := func(row, col, reach int, dark func(distance int) bool) {
		for dr := -reach; dr <= reach; dr++ {
			for dc := -reach; dc <= reach; dc++ {
				set(row+dr, col+dc, dark(max(dr, -dr, dc, -dc)))
			}
		}
	}
	finder := func(d int) bool { return d != 2 && d != 4 }
	ring(3, 3, 4, finder)
	ring(3, size-4, 4, finder)
	ring(size-4, 3, 4, finder)
	last := len(l.alignment) - 1
	for i, row := range l.alignment {
		for j, col := range l.alignment {
			if i == 0 && j == 0 || i == 0 && j == last || i == last && j == 0 {
				continue // a finder is there
			}
			ring(row, col, 2, func(d int) bool { return d != 1 })
		}
	}
	format := formatBits(mask)
	for i := range 15 {
		dark := format>>i&1 != 0
		switch { // around the top left finder
		case i < 6:
			set(i, 8, dark)
		case i < 8:
			set(i+1, 8, dark)
		case i == 8:
			set(8, 7, dark)
		default:
			set(8, 14-i, dark)
		}
		if i < 8 { // split over the other two
			set(8, size-1-i, dark)
		} else {
			set(size-15+i, 8, dark)
		}
	}
	set(size-8, 8, true)
	if version >= 7 {
		bits := versionBits(version)
		for i := range 18 {
			dark := bits>>i&1 != 0
			set(i/3, size-11+i%3, dark)
			set(size-11+i%3, i/3, dark)
		}
	}

	// The data snakes up and down in columns two wide, from the right.
	bit := 0
	for right := size - 1; right > 0; right -= 2 {
		if right == 6 {
			right--
		}
		for step := range size {
			row := step
			if (size-1-right)/2%2 == 0 {
				row = size - 1 - step
			}
			for _, col := range []int{right, right - 1} {
				if fixed[row][col] {
					continue
				}
				dark := bit/8 < len(data) && data[bit/8]>>(7-bit%8)&1 != 0
				code[row][col] = dark != masks[mask](row, col)
				bit++
			}
		}
	}
	return code
}

// penalty scores mask readability according to ISO/IEC 18004; lower is better.
func penalty(c Code) int {
	size, total, darkCount := len(c), 0, 0
	at := func(row, col int, flip bool) bool {
		if flip {
			return c[col][row]
		}
		return c[row][col]
	}
	for _, flip := range []bool{false, true} {
		for row := range size {
			run := 1
			history := 0
			for col := range size {
				dark := at(row, col, flip)
				history = history << 1 & 0x7ff
				if dark {
					history |= 1
				}
				if col >= 10 && (history == 0b10111010000 || history == 0b00001011101) {
					total += 40
				}
				if col > 0 && dark == at(row, col-1, flip) {
					if run++; run == 5 {
						total += 3
					} else if run > 5 {
						total++
					}
				} else {
					run = 1
				}
			}
		}
	}
	for row := range size {
		for col := range size {
			if c[row][col] {
				darkCount++
			}
			if row > 0 && col > 0 && c[row][col] == c[row-1][col] && c[row][col] == c[row][col-1] && c[row][col] == c[row-1][col-1] {
				total += 3
			}
		}
	}
	percent := darkCount * 100 / (size * size)
	return total + max(percent-50, 50-percent)/5*10
}
