package captcha

import (
	"bytes"
	"crypto/rand"
	"image"
	"image/color"
	"image/png"
	"math/big"
)

// 5x7 glyphs. Ambiguous characters are not in the alphabet.
var glyphs = map[byte][7]string{
	'2': {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"10010", "10010", "10010", "11111", "00010", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"01110", "10000", "11110", "10001", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00001", "01110"},
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01111", "10000", "10000", "10000", "10000", "10000", "01111"},
	'D': {"11110", "10001", "10001", "10001", "10001", "10001", "11110"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01111", "10000", "10000", "10111", "10001", "10001", "01110"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'J': {"00111", "00010", "00010", "00010", "00010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "01010", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "10101", "01010"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
}

const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

func Code(n int) (string, error) {
	if n <= 0 {
		n = 5
	}
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}

func PNG(code string) ([]byte, error) {
	const scale = 4
	w := (6*len(code) + 2) * scale
	h := 12 * scale
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{244, 241, 234, 255}
	fg := color.RGBA{30, 36, 48, 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, bg)
		}
	}
	// A few noise lines so the file is not a bare bitmap, still readable in tests.
	for i := 0; i < 4; i++ {
		y := (i*3 + 2) * scale
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{180, 170, 150, 255})
		}
	}
	for i, ch := range []byte(code) {
		g, ok := glyphs[ch]
		if !ok {
			continue
		}
		ox := (2 + i*6) * scale
		oy := 2 * scale
		for row, bits := range g {
			for col := 0; col < len(bits); col++ {
				if bits[col] != '1' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						img.Set(ox+col*scale+dx, oy+row*scale+dy, fg)
					}
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decode reads a PNG produced by PNG. It is for tests and local checks, not a general OCR.
func Decode(pngBytes []byte) (string, error) {
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return "", err
	}
	const scale = 4
	b := img.Bounds()
	w := b.Dx()
	if w%scale != 0 || b.Dy() < 7*scale {
		return "", errGlyph("图片尺寸对不上")
	}
	cells := w / scale
	if cells < 8 || (cells-2)%6 != 0 {
		return "", errGlyph("图片尺寸对不上")
	}
	n := (cells - 2) / 6
	out := make([]byte, 0, n)
	for i := 0; i < n; i++ {
		ox := b.Min.X + (2+i*6)*scale
		oy := b.Min.Y + 2*scale
		var rows [7]string
		for row := 0; row < 7; row++ {
			bits := make([]byte, 5)
			for col := 0; col < 5; col++ {
				x := ox + col*scale + scale/2
				y := oy + row*scale + scale/2
				if darkPixel(img.At(x, y)) {
					bits[col] = '1'
				} else {
					bits[col] = '0'
				}
			}
			rows[row] = string(bits)
		}
		ch, ok := matchGlyph(rows)
		if !ok {
			return "", errGlyph("有一个字符对不上")
		}
		out = append(out, ch)
	}
	return string(out), nil
}

func darkPixel(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r/257 < 80 && g/257 < 80 && b/257 < 80
}

func matchGlyph(rows [7]string) (byte, bool) {
	for ch, g := range glyphs {
		same := true
		for i := range rows {
			if rows[i] != g[i] {
				same = false
				break
			}
		}
		if same {
			return ch, true
		}
	}
	return 0, false
}

type glyphError string

func (e glyphError) Error() string { return string(e) }

func errGlyph(msg string) error { return glyphError(msg) }
