package city

import (
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"math"
	"strconv"
)

func (m *model) store(v venue) {
	c := paint[v]
	h := float32(6.6) + float32((v+1)%3)*1.45
	// An open shopfront leads to a continuous room with its own floor, walls and lighting.
	m.box(cream, 0, -.06, -3.5, 11, .12, 7)
	m.box(ink, 0, 2.3, -7, 11, 4.6, .25)
	m.box(c, 0, (h+4)/2, -3.5, 10.9, h-4, 7)
	m.box(cream, 0, h, -3.5, 11.35, .28, 7.5)
	m.box(ink, 0, 4.04, -3.5, 11.18, .18, 7.3)
	m.box(c, 0, 3.84, .04, 3.5, .55, .34)
	m.box(light, 0, 3.54, .16, 3.5, .08, .14)
	for j := -2; j <= 2; j++ {
		x := float32(j) * 2.02
		pane := uint32(glass)
		if m.night && j%2 == 0 {
			pane = light
		}
		m.box(ink, x, 5.42, .02, 1.64, 1.98, .18)
		m.box(pane, x, 5.45, .12, 1.46, 1.72, .04)
		m.box(cream, x, 5.45, .15, .085, 1.75, .08)
		m.box(cream, x, 4.46, .21, 1.87, .15, .47)
		if h > 7 {
			m.box(ink, x, 7.1, .02, 1.59, .58, .15)
			m.box(pane, x, 7.1, .11, 1.38, .4, .04)
		}
	}
	for _, s := range []float32{-1, 1} {
		x := 3.6 * s
		m.box(c, s*5.4, 2, -3.5, .25, 4, 7)
		m.box(cream, x, 1.98, -.12, 3.78, 4, .3)
		m.box(ink, x, 1.73, .06, 3.24, 2.68, .17)
		m.box(glass, x, 1.74, .16, 3.02, 2.39, .04)
		for _, dx := range []float32{-.96, .74} {
			m.box(0x94d2d6, x+dx, 1.78, .19, .19, 1.79, .025).RotZ = -.38
		}
		for i := -3; i <= 3; i++ {
			px := x + float32(i)*.43
			m.cylinder(jade, px, .77, .42, .11, .36)
			m.ball([]uint32{coral, cream, brass}[(i+3)%3], px, .99, .42, .135)
		}
		m.box(brass, x, 1.74, .19, .12, 2.42, .1)
		m.box(c, x, .42, .25, 3.42, .48, .6)
		m.box(ink, s*1.75, 1.78, .07, .27, 3.56, .4)
		m.box(c, s*3.42, 1.95, -3.49, .18, 3.9, 6.62)
		m.box(brass, s*3.3, 1.02, -3.41, .08, .15, 6.51)
		for j := 0; j < 3; j++ {
			z := -1.48 - float32(j)*1.83
			m.box(ink, s*3.27, 2.25, z, .14, 1.52, 1.25)
			m.box(cream, s*3.18, 2.25, z, .06, 1.33, 1.07)
			m.box(c, s*3.13, 2.25, z, .05, .93, .77)
		}
		m.cylinder(ink, 2.4*s, 3.5, -3, .032, 1)
		m.cylinder(brass, 2.4*s, 3, -3, .4, .23)
		m.ball(light, 2.4*s, 2.91, -3, .21)
		// Planters sit outside the street's walking envelope.
		m.cylinder(ink, 5.83*s, .39, -.51, .49, .8)
		m.cylinder(0x84513c, 5.83*s, 1.35, -.51, .13, 2.25)
		m.ball(0x20826b, 5.83*s, 2.92, -.51, 1.12)
		m.ball(0x69b875, 5.83*s, 3.7, -.51, .89)
	}
	for j := -8; j <= 8; j++ {
		x := float32(j) * .64
		col := c
		if j%2 == 0 {
			col = cream
		}
		m.box(col, x, 3.68, .65, .64, .13, 1.5).RotX = .32
		m.box(col, x, 3.3, 1.32, .64, .34, .11)
	}
	if v == market || v == music {
		for j := -5; j <= 5; j++ {
			x := float32(j)
			m.cylinder(ink, x, 3.1, 1.21, .025, .34)
			m.ball([]uint32{pink, light, mint}[(j+6)%3], x, 2.82, 1.21, .18)
		}
	}
	if v == cafe || v == music {
		m.box(ink, 0, 4.44, .53, 10.12, .13, 1.07)
		m.box(brass, 0, 5.24, 1.01, 10.12, .071, .07)
		for j := -14; j <= 14; j++ {
			m.box(ink, float32(j)*.35, 4.86, 1.01, .045, .8, .045)
		}
	}
	m.roof(v, h)
	m.box(ink, 0, 1.87, -6.42, 6.7, 3.82, .36)
	m.interior(v)
	m.box(c, 0, .48, -5.68, 6.32, .96, 1.6)
	m.box(cream, 0, .97, -5.68, 6.44, .1, 1.76)
	m.box(light, 0, .85, -4.83, 6.27, .035, .025)
	m.parts = append(m.parts, sceneformat.ObjectDoc{ID: "bulb" + strconv.Itoa(int(v)), Y: 3, PosZ: -3.65, Light: &sceneformat.LightDoc{Kind: "point", Intensity: sceneformat.Float32(13), Color: "#fff0d3", Range: 6}})
	for i := 0; i < keyCount(v); i++ {
		m.prop(v, i)
	}
}

func (m *model) roof(v venue, h float32) {
	y := h + 1.1
	switch v {
	case cafe:
		m.cylinder(cream, 0, y, -1.48, 1.2, 1.83)
		m.cylinder(0x6c3625, 0, y+.93, -1.48, 1.09, .06)
		m.cylinder(cream, 0, h+.21, -1.48, 1.68, .14)
		m.cylinder(cream, 1.06, y, -1.48, .78, .35).RotX = math.Pi / 2
		m.cylinder(coral, 1.06, y, -1.48, .5, .38).RotX = math.Pi / 2
	case garden:
		for j := -2; j <= 2; j++ {
			m.ball(jade, float32(j)*1.99, h+.4, -1.4, 1.08)
		}
		for j := 0; j < 6; j++ {
			a := float32(j) * math.Pi / 3
			m.ball(pink, cos(a)*.86, y+sin(a)*.86, -.27, .51)
		}
		m.ball(light, 0, y, -.06, .54)
	case sky:
		m.ball(0x7394bf, 0, h, -3, 2.85)
		m.cylinder(ink, 1.3, h+2.2, -2, .51, 3.6).RotZ = -.97
		m.cylinder(mint, 2.8, h+3.22, -2, .62, .27).RotZ = -.97
	case arcade:
		for j, row := range []string{"10101", "01110", "11011", "11111", "01010"} {
			for k, b := range row {
				if b == '1' {
					m.box(pink, float32(k-2)*.58, y+float32(2-j)*.58, -.54, .56, .56, .61)
				}
			}
		}
	case market:
		for j := -2; j <= 2; j++ {
			x := float32(j) * 1.6
			m.cylinder(ink, x, y, -1, .34, 2.15)
			m.shape("sphere", luminous|0xff6739, x, y, -1, 1.37, 1.81, 1.36)
		}
	case music:
		for i, col := range []uint32{ink, coral, light} {
			m.cylinder(col, 0, y, -.82+float32(i)*.16, []float32{1.65, .72, .16}[i], .28).RotX = math.Pi / 2
		}
	}
}

func keyCount(v venue) int { return [count]int{9, 3, 6, 3, 5, 3}[v] }

// Interaction points are the centers of the same meshes that receive the user's taps.
func keyPoint(v venue, i int) vec {
	p := vec{X: float32(i-1) * 1.03, Y: 1.62, Z: -counter}
	switch v {
	case garden, arcade:
		p.X = float32(i%3-1) * .83
		p.Y = 2.49 - float32(i/3)*.59
	case music:
		p.X = float32(i-2) * .59
	case sky:
		p.Y = 1.27
	}
	return p
}
func (m *model) prop(v venue, i int) {
	p := keyPoint(v, i)
	x, y, z := p.X, p.Y, p.Z
	switch v {
	case garden:
		m.box(0x794833, x, y-.15, z, .72, .22, .42)
		m.box(0xa87a4e, x, y-.29, z-.27, .83, .06, 1.25)
		m.cylinder(jade, x, y+.04, z, .037, .26)
		m.ball(0x83cd68, x-.08, y, z, .08)
	case arcade:
		m.box(0x8e5aec, x, y, z, .76, .53, .28)
		m.box(ink, x, y, z-.45, .72, .48, .82)
		m.box(ink, x, y, z+.14, .67, .46, .08)
	case market:
		m.box(brass, x, 1.14, z, .93, .3, .69)
		for j := -1; j <= 1; j++ {
			m.ball([]uint32{coral, 0xe1a23a, 0xe97831}[i], x+float32(j)*.22, 1.4, z, .18)
		}
	case music:
		m.box(cream, x, 1.49, z, .54, .88, .46)
		m.box([]uint32{pink, light, mint, 0x5da2e6, 0xc37bee}[i], x, 1.91, z+.24, .51, .14, .06)
	case cafe:
		m.cylinder([]uint32{0x643a24, cream, 0x83c3ea}[i], x, 1.54, z, .34, .97)
		m.cylinder(brass, x, 2.05, z, .38, .11)
		m.ball(ink, x, 2.16, z, .082)
	case sky:
		m.cylinder([]uint32{light, mint, pink}[i], x, y, z, .21, .24).RotX = math.Pi / 2
		m.box(ink, x, 1.17, z-.13, .54, .34, .3)
	}
}

func (m *model) interior(v venue) {
	switch v {
	case cafe:
		m.box(0x67442e, 0, 2.2, -6.18, 6.54, 3.9, .12)
		for _, y := range []float32{1.9, 2.65, 3.42} {
			m.box(0xd09557, 0, y, -5.95, 6.55, .09, .45)
			for j := -6; j <= 6; j++ {
				if abs(float32(j)) < 3 {
					continue
				}
				x := float32(j) * .45
				m.cylinder([]uint32{brass, cream, jade, coral}[(j+6)%4], x, y+.21, -5.89, .14, .33)
				m.cylinder(ink, x, y+.4, -5.89, .15, .057)
			}
		}
		m.box(ink, 0, 2.98, -5.66, 2.3, 1.05, .12)
		m.box(cream, 0, 2.89, -5.56, .55, .36, .07)
		m.box(cream, 0, 2.63, -5.56, .84, .052, .07)
		for j := -1; j <= 1; j++ {
			m.box(light, float32(j)*.16, 3.26, -5.56, .04, .19, .03).RotZ = -.18
		}
	case garden:
		m.box(0x39896c, 0, 2.39, -6.12, 6.43, 3.25, .15)
		for i := -5; i <= 5; i++ {
			m.box(0xaac384, float32(i)*.56, 2.36, -6, .06, 3.3, .07)
		}
		for _, s := range []float32{-1, 1} {
			for j := 0; j < 4; j++ {
				x := s * (1.69 + float32(j)*.4)
				y := float32(1.8) + .77*abs(sin(float32(j)*2))
				m.cylinder(0xb86845, x, 1.33, -5.63, .29, .62)
				m.shape("sphere", []uint32{jade, 0x87bd36, 0x62ab55, 0x3eb784}[j], x, y, -5.63, .65, 2*y-2.8, .68)
				m.ball(pink, x, 2*y-1.4, -5.63, .14)
			}
		}
	case arcade:
		for k := -2; k <= 2; k++ {
			m.box(mint, float32(k)*.66, 1.38, -5.56, .42, .055, .15)
		}
		m.box(0x292048, 0, 2.15, -5.92, 3.13, 2.39, .58)
		for _, s := range []float32{-1, 1} {
			m.box(pink, s*1.49, 2.15, -5.6, .06, 2.37, .09)
			for j := 0; j < 6; j++ {
				m.box(mint, s*2.37, 1.45+.37*float32(j), -6, .64, .11, .16).RotZ = s * .51
			}
			m.cylinder(ink, s*1.45, 1.26, -5, .052, .47)
			m.ball(coral, s*1.45, 1.51, -5, .125)
		}
		for i := -4; i <= 4; i++ {
			m.box(pink, float32(i)*.28, 3.03, -5.51, .21, .12, .1)
		}
	case music:
		for _, s := range []float32{-1, 1} {
			x := s * 2.27
			m.box(0x14142a, x, 2.24, -5.83, 1.32, 2.42, .59)
			for _, y := range []float32{1.75, 2.78} {
				for i, c := range []uint32{mint, ink, 0x424962, 0x161624} {
					m.cylinder(c, x, y, -5.5+float32(i)*.035, []float32{.48, .44, .32, .17}[i], .055).RotX = math.Pi / 2
				}
			}
		}
		for j := -7; j <= 7; j++ {
			h := float32(.28) + abs(sin(float32(j)*2.2))*.9
			m.box([]uint32{mint, pink, light}[(j+7)%3], float32(j)*.18, 2.13+h*.5, -6, .105, h, .08)
		}
	case market:
		for i := -6; i <= 6; i++ {
			x := float32(i) * .47
			m.box([]uint32{coral, cream}[(i+6)%2], x, 3.22, -5.96, .47, 1.12, .15)
		}
		for j := -3; j <= 3; j++ {
			x := float32(j) * .83
			m.cylinder(ink, x, 2.35, -5.71, .13, .89)
			m.shape("sphere", []uint32{luminous | 0xff613a, light}[(j+3)%2], x, 2.35, -5.71, .55, .73, .55)
		}
	case sky:
		for i := 0; i < 60; i++ {
			x := 3 * sin(float32(i)*27)
			y := 2.42 + 1.38*sin(float32(i)*.72)
			m.box(light, x, y, -6.15, .026, .026, .026)
		}
		m.ball(light, 0, 2.41, -5.98, .15)
		for _, s := range []float32{-1, 1} {
			m.cylinder(ink, s*2.24, 1.55, -5.65, .07, 1.06)
			m.cylinder(brass, s*2.24, 2.19, -5.65, .18, 1.29).RotZ = s * .89
			m.cylinder(mint, s*1.73, 2.61, -5.65, .22, .08).RotZ = s * .89
		}
	}
}
