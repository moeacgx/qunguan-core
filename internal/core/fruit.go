package core

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
)

// 题面与九个选项独立绘制，客户端只拿到图片，提交所选的位置。
func fruitPuzzle(board, answer []int) (string, []string, error) {
	encode := func(img *image.RGBA) (string, error) {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return "", err
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
	}
	hint := image.NewRGBA(image.Rect(0, 0, 80*len(answer), 80))
	for i, position := range answer {
		paintFruit(hint, i*80, board[position])
	}
	tiles := make([]string, len(board))
	for i, fruit := range board {
		tile := image.NewRGBA(image.Rect(0, 0, 80, 80))
		paintFruit(tile, 0, fruit)
		str, err := encode(tile)
		if err != nil {
			return "", nil, err
		}
		tiles[i] = str
	}
	target, err := encode(hint)
	return target, tiles, err
}

func paintFruit(dst *image.RGBA, left, kind int) {
	const (
		green  = 0x299456
		dark   = 0x216139
		red    = 0xe93c51
		yellow = 0xffca36
		white  = 0xfff8dd
	)
	angle := float64(randInt(-12, 12)) * math.Pi / 180
	sn, cs := math.Sincos(angle)
	shift := randInt(-2, 2)
	oval := func(x, y, rx, ry, c int) {
		col := color.RGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 255}
		for j := -ry; j <= ry; j++ {
			for i := -rx; i <= rx; i++ {
				if i*i*ry*ry+j*j*rx*rx > rx*rx*ry*ry {
					continue
				}
				u, v := float64(x+i-40), float64(y+j-40)
				px := left + 40 + int(math.Round(cs*u-sn*v)) + shift
				py := 40 + int(math.Round(sn*u+cs*v))
				dst.SetRGBA(px, py, col)
				dst.SetRGBA(px+1, py, col)
			}
		}
	}
	stem := func() { oval(40, 18, 2, 10, 0x865439); oval(48, 13, 8, 4, green) }
	switch kind {
	case 0: // 苹果
		stem()
		oval(31, 43, 17, 23, red)
		oval(49, 43, 17, 23, red)
		oval(25, 35, 3, 6, 0xffa4a4)
	case 1: // 橙子
		stem()
		oval(40, 43, 25, 25, 0xf68a18)
		oval(30, 30, 6, 3, 0xffce6c)
	case 2: // 葡萄
		stem()
		for i := 0; i < 3; i++ {
			for j := 0; j < 3-i; j++ {
				oval(23+i*8+j*17, 31+i*15, 10, 10, 0x8447bc+i*0x100906)
				oval(20+i*8+j*17, 28+i*15, 3, 2, 0xd5aaec)
			}
		}
	case 3: // 西瓜
		for y := 0; y <= 31; y++ {
			w := int(math.Sqrt(float64(31*31 - y*y)))
			oval(40, 27+y, max(1, w), 1, dark)
			if y < 27 {
				oval(40, 27+y, max(1, w-4), 1, white)
			}
			if y < 23 {
				oval(40, 27+y, max(1, w-8), 1, red)
			}
		}
		for _, p := range [][2]int{{27, 33}, {40, 42}, {52, 34}} {
			oval(p[0], p[1], 2, 3, 0x422438)
		}
	case 4: // 梨
		stem()
		oval(40, 36, 13, 21, 0xb0c936)
		oval(40, 51, 22, 18, 0xb0c936)
		oval(29, 48, 3, 6, 0xeaf28a)
	case 5: // 猕猴桃
		oval(40, 40, 28, 28, 0x916339)
		oval(40, 40, 24, 24, 0x8ac937)
		oval(40, 40, 9, 11, white)
		for i := 0; i < 12; i++ {
			a := float64(i) * math.Pi / 6
			oval(40+int(15*math.Cos(a)), 40+int(15*math.Sin(a)), 1, 2, 0x3a4021)
		}
	case 6: // 樱桃
		for i := 0; i < 35; i++ {
			oval(42-i/2, 13+i, 2, 2, dark)
			oval(42+i/3, 13+i, 2, 2, dark)
		}
		oval(50, 13, 9, 4, green)
		oval(24, 50, 14, 14, 0xbc2245)
		oval(54, 52, 14, 14, red)
		oval(20, 45, 3, 3, white)
		oval(49, 47, 3, 3, white)
	case 7: // 柠檬
		oval(40, 41, 32, 9, yellow)
		oval(40, 41, 27, 21, yellow)
		oval(31, 31, 9, 3, 0xffed87)
		oval(51, 17, 10, 4, green)
	case 8: // 菠萝
		oval(40, 16, 4, 12, green)
		oval(30, 19, 7, 9, dark)
		oval(50, 19, 7, 9, dark)
		oval(40, 46, 20, 24, 0xe8a327)
		for i := 0; i < 4; i++ {
			for j := 0; j < 3; j++ {
				oval(28+j*10+(i%2)*4, 32+i*9, 3, 3, 0xffdb6b)
			}
		}
	}
}
