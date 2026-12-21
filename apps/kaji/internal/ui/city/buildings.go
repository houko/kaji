package city

import "github.com/nsgo-dev/nsgo/core"

func (a art) lamp(x, y float32) {
	a.rect(rgb(0x313251), x-2, y-55, 4, 55, 1)
	a.oval(rgb(0x343358), x, y, 7, 3)
	if a.night {
		a.oval(core.RGBA(0xffc667, .24), x, y-54, 23, 23)
	}
	a.oval(rgb(0xffdf83), x, y-54, 9, 9)
	a.rect(rgb(0x343358), x-10, y-65, 20, 5, 2)
}

func (a art) tree(x, y, s float32) {
	a.Save().Translate(x, y).Scale(s, s)
	a.oval(core.RGBA(0x222143, .22), -6, 0, 30, 7)
	a.rect(a.color(0x734840, 0x453355), -4, -42, 8, 45, 3)
	a.oval(a.color(0x187966, 0x173957), 0, -51, 26, 33)
	a.oval(a.color(0x40ac70, 0x176371), -5, -59, 23, 27)
	a.oval(a.color(0x97d26f, 0x54ae94), -11, -67, 14, 16)
	a.oval(a.color(0xcadc77, 0x99d2ae), -16, -71, 5, 7)
	a.Restore()
}

func (a art) car(x, y float32, left bool) {
	a.Save().Translate(x, y)
	if left {
		a.Scale(-1, 1)
	}
	paint := rgb(0xffb725)
	if left {
		paint = rgb(0xf46a5e)
	}
	a.oval(core.RGBA(0x0c1436, .32), 0, 2, 42, 6)
	if a.night {
		a.path(core.RGBA(0xffecaa, .23), 31, -10, 86, -18, 86, 3, 31, -5)
	}
	a.rect(paint, -26, -26, 45, 23, 10)
	a.rect(rgb(0x22385b), -21, -23, 35, 12, 5)
	a.rect(paint, -6, -24, 4, 17, 1)
	a.rect(paint, -34, -14, 68, 14, 5)
	a.rect(rgb(0xfff6cc), 26, -11, 8, 5, 2)
	for _, dx := range []float32{-21, 20} {
		a.oval(rgb(0x1c2841), dx, -1, 7, 7)
		a.oval(rgb(0xbbcbd4), dx, -1, 3, 3)
	}
	a.Restore()
}

func (a art) person(x, y, s, t float32, moving, player bool) {
	a.Save().Translate(x, y).Scale(s, s)
	defer a.Restore()
	a.oval(core.RGBA(0x102046, .28), 0, 0, 18, 5)
	step := float32(0)
	if moving {
		step = sin(13*t) * 4
	}
	coat := rgb(0xff7965)
	ink := rgb(0x252441)
	if player {
		coat = rgb(0xffc23d)
		a.SetStrokeColor(rgb(0xfffaaf)).SetLineWidth(3).BeginPath().Ellipse(0, 0, 21, 7).Stroke()
		a.path(ink, -10, -71, 10, -71, 0, -58)
		a.path(coat, -7, -70, 7, -70, 0, -61)
	}
	for _, k := range []float32{-1, 1} {
		a.line(ink, 7, k*5, -15, k*(5+step), -2)
		a.oval(rgb(0xfff0dc), k*(5+step), -2, 5, 3)
	}
	a.rect(ink, -13, -30, 26, 20, 7)
	a.rect(coat, -11, -29, 22, 17, 6)
	a.rect(ink, -16, -51, 32, 26, 10)
	a.rect(rgb(0xffd4aa), -13, -44, 26, 17, 8)
	for _, k := range []float32{-1, 1} {
		a.oval(ink, k*6, -36, 2, 3)
	}
	a.rect(ink, -14, -54, 28, 13, 6)
	if player {
		a.rect(coat, -14, -55, 28, 10, 5)
		a.rect(rgb(0xffe27e), -16, -49, 34, 5, 2)
	}
}

func (a art) venue(v venue, t float32, stamped bool) {
	deep := a.color(0x344262, 0x171c3e)
	cream := a.color(0xffedc6, 0xffcc83)
	a.oval(core.RGBA(0x212042, .24), 2, -23, 135, 27)
	switch v {
	case garden:
		a.rect(a.color(0x6abf74, 0x206a64), -108, -130, 223, 107, 32)
		for _, x := range []float32{-72, 76} {
			a.tree(x, -81, 1.03)
			a.tree(x+18, -65, .72)
		}
		for j := 0; j < 18; j++ {
			x := float32(j%9*22 - 88)
			y := -39 - float32(j/9)*13
			a.oval(rgb(0x167761), x, y+3, 10, 6)
			a.oval([]core.Color{rgb(0xff7878), cream, rgb(0xfbb038)}[j%3], x, y, 6, 5)
		}
		for i := 0; i < 2; i++ {
			y := -47 - float32(i*38)
			r := float32(59 - i*29)
			a.oval(deep, 0, y+6, r, 17)
			a.oval(cream, 0, y, r, 16)
			a.oval(rgb(0x36cfdb), 0, y, r-6, 12)
			a.rect(cream, -6, y-38, 12, 38, 5)
			for j := 0; j < 12; j++ {
				u := cycle(t+float32(j)/6, 1)
				dx := 1 - float32(j%2)*2
				a.oval(rgb(0xebfff7), dx*u*(r-7), y-34-55*u+87*u*u, 3, 4)
			}
		}
	case market:
		for j := -1; j <= 1; j++ {
			x := float32(j * 68)
			a.rect(deep, x-31, -98, 63, 73, 3)
			a.rect(rgb(0xffae55), x-25, -83, 51, 38, 2)
			a.rect(rgb(0xba474c), x-32, -55, 65, 28, 3)
			a.rect(cream, x-33, -56, 67, 6, 1)
			for k := 0; k < 4; k++ {
				a.oval([]core.Color{rgb(0xfc6161), rgb(0xffe796), rgb(0x49a882)}[j+1], x-20+float32(k*14), -61, 7, 6)
			}
			a.path(rgb(0x9c3744), x-40, -86, x-22, -117, x+25, -117, x+40, -86)
			a.rect(rgb(0xf55848), x-40, -93, 80, 9, 3)
		}
		for _, x := range []float32{-104, 104} {
			a.rect(deep, x, -162, 5, 139, 1)
		}
		for j := -5; j <= 5; j++ {
			x := float32(j * 20)
			y := -136 - float32(j*j)*.8
			a.line(deep, 2, x-10, y, x+10, y)
			a.rect(deep, x-2, y, 4, 26, 1)
			if a.night {
				a.oval(core.RGBA(0xffbf57, .24), x, y+13, 17, 20)
			}
			a.oval(rgb(0xff6448), x, y+13, 9, 11)
			a.oval(rgb(0xffc959), x, y+13, 5, 10)
		}
	default:
		facade := [count]uint32{0, 0xe57757, 0x7959b1, 0, 0x26969a, 0x586cad}
		wall := rgb(facade[v])
		a.path(deep, 98, -22, 126, -47, 126, -137, 98, -112)
		a.rect(wall, -99, -115, 199, 94, 3)
		a.path(cream, -102, -114, -75, -139, 129, -139, 101, -114)
		a.rect(deep, -103, -115, 205, 8, 2)
		if a.night {
			a.rect(core.RGBA(0x131841, .36), -99, -105, 197, 84, 1)
		}
		a.rect(deep, -102, -28, 204, 8, 2)
		a.rect(cream, -29, -29, 58, 8, 2)
		a.rect(deep, -22, -83, 44, 55, 4)
		a.rect(a.color(0x79bbba, 0xffc569), -17, -77, 34, 45, 2)
		a.rect(deep, -2, -78, 4, 48, 0)
		for _, x := range []float32{-62, 62} {
			a.rect(deep, x-26, -81, 52, 47, 6)
			a.rect(a.color(0x97dbe0, 0xffb85d), x-22, -76, 44, 36, 3)
			a.rect(deep, x-2, -78, 4, 39, 0)
			a.rect(cream, x-28, -39, 56, 6, 2)
			a.line(core.RGBA(0xffffff, .57), 3, x+7, -56, x+16, -71)
		}
		switch v {
		case cafe:
			for j := 0; j < 13; j++ {
				c := cream
				if j%2 == 0 {
					c = rgb(0xea514a)
				}
				x := -104 + float32(j)*16
				a.rect(c, x, -101, 16, 26, 6)
				a.rect(c, x, -101, 16, 16, 0)
			}
			a.oval(deep, 24, -145, 15, 14)
			a.oval(cream, 24, -145, 11, 10)
			a.oval(deep, 24, -145, 6, 6)
			a.rect(cream, -26, -160, 54, 39, 14)
			a.oval(rgb(0x884533), 1, -156, 23, 6)
			a.oval(rgb(0xffda92), 1, -156, 10, 3)
			a.rect(cream, -33, -125, 68, 6, 3)
			for _, x := range []float32{-80, 83} {
				a.rect(deep, x-3, -50, 6, 37, 2)
				a.oval(cream, x, -41, 19, 8)
				a.oval(wall, x-10, -46, 5, 5)
			}
		case music:
			a.rect(deep, -92, -105, 184, 23, 2)
			for i := 0; i < 26; i++ {
				h := float32(9) + sin(float32(i)+t*5)*7
				a.rect(rgb(0x70fccc), -89+float32(i*7), -86-h, 4, h, 2)
			}
			a.oval(deep, 0, -140, 37, 37)
			for _, r := range []float32{27, 31} {
				a.SetStrokeColor(rgb(0x596580)).SetLineWidth(2).BeginPath().Ellipse(0, -140, r, r).Stroke()
			}
			a.oval(rgb(0xff6561), 0, -140, 15, 15)
			a.oval(cream, 0, -140, 4, 4)
			a.line(cream, 5, 42, -164, 22, -133)
		case arcade:
			a.rect(deep, -95, -109, 190, 24, 4)
			a.text(rgb(0xff9bdf), "P L A Y", -1, -91, 17)
			for i := 0; i < 10; i++ {
				a.oval(rgb(0x8cedff), -84+float32(i%5*16+i/5*104), -97, 3, 3)
			}
			for i, row := range []string{"0100010", "0011100", "0111110", "1101011", "1111111", "0100010", "1010101"} {
				for j, ch := range row {
					if ch == '1' {
						a.rect(rgb(0xff78bc), float32(j*8-28), float32(i*8-173), 8, 8, 0)
					}
				}
			}
		case sky:
			a.oval(a.color(0x94beeb, 0x6373b7), 0, -115, 64, 58)
			a.oval(a.color(0xd6e6f2, 0x8fa8d5), -12, -115, 49, 57)
			a.rect(wall, -75, -120, 150, 60, 4)
			a.rect(deep, -74, -117, 148, 8, 1)
			a.line(deep, 22, 4, -133, 58, -162)
			a.line(cream, 12, 5, -134, 59, -163)
			a.line(deep, 10, 53, -174, 66, -151)
			a.rect(deep, -75, -87, 150, 53, 2)
			for j := -2; j <= 2; j++ {
				a.oval(cream, float32(j*30), -61, 9, 14)
			}
		}
	}
	if stamped {
		a.oval(deep, 88, -148, 22, 22)
		a.oval(rgb(0xffcf5d), 88, -148, 18, 18)
		a.line(deep, 4, 78, -148, 85, -141)
		a.line(deep, 4, 85, -141, 98, -156)
	}
}
