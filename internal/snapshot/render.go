package snapshot

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Style says how the picture looks around the terminal text.
type Style struct {
	Title  string
	Fg, Bg [3]uint8 // the terminal's default colors
	Scale  float64  // 2 for a Retina picture
}

type faces struct {
	fonts  [4]*sfnt.Font // regular, bold, italic, bold italic
	faces  [4]font.Face
	backup []font.Face // for characters the main font lacks
	buf    sfnt.Buffer
}

// Render draws the screen in a window with rounded corners and a shadow.
func Render(s *Screen, st Style) (*image.RGBA, error) {
	sc := st.Scale
	size := 14 * sc
	fc, err := loadFaces(size)
	if err != nil {
		return nil, err
	}
	adv, _ := fc.faces[0].GlyphAdvance('M')
	cellW := float64(adv) / 64
	cellH := math.Round(size * 1.55)
	m := fc.faces[0].Metrics()
	ascent := float64(m.Ascent) / 64
	descent := float64(m.Descent) / 64
	baseline := (cellH-(ascent+descent))/2 + ascent

	cols := 0
	for _, row := range s.Rows {
		w := 0
		for _, c := range row {
			w += c.Width
			if c.Rune != ' ' || c.Bg.Kind != 0 {
				cols = max(cols, w)
			}
		}
	}
	cols = max(cols, 20)

	pad := 28 * sc
	bar := 44 * sc
	margin := 56 * sc
	winW := float64(cols)*cellW + 2*pad
	winH := float64(len(s.Rows))*cellH + bar + pad
	W := int(math.Ceil(winW + 2*margin))
	H := int(math.Ceil(winH + 2*margin + 12*sc))
	img := image.NewRGBA(image.Rect(0, 0, W, H))

	bg := rgb(st.Bg)
	fg := rgb(st.Fg)
	ink := color.RGBA{255, 255, 255, 255}
	if luma(st.Bg) > 0.5 {
		ink = color.RGBA{0, 0, 0, 255}
	}
	x0, y0 := margin, margin
	radius := 14 * sc

	// The shadow: the window's shape, blurred, a little lower.
	shadow := image.NewAlpha(img.Bounds())
	fillRound(shadow, x0, y0+10*sc, winW, winH, radius, color.Alpha{110})
	blur(shadow, int(22*sc))
	draw.DrawMask(img, img.Bounds(), image.NewUniform(color.RGBA{0, 0, 0, 255}), image.Point{}, shadow, image.Point{}, draw.Over)

	// The window, with a hairline border.
	border := image.NewAlpha(img.Bounds())
	fillRound(border, x0-sc, y0-sc, winW+2*sc, winH+2*sc, radius+sc, color.Alpha{255})
	draw.DrawMask(img, img.Bounds(), image.NewUniform(mix(bg, ink, 0.14)), image.Point{}, border, image.Point{}, draw.Over)
	body := image.NewAlpha(img.Bounds())
	fillRound(body, x0, y0, winW, winH, radius, color.Alpha{255})
	draw.DrawMask(img, img.Bounds(), image.NewUniform(bg), image.Point{}, body, image.Point{}, draw.Over)

	// Three quiet dots and the title.
	dot := mix(bg, ink, 0.2)
	for i := 0; i < 3; i++ {
		cx := x0 + pad + float64(i)*20*sc
		fillCircle(img, cx, y0+bar/2, 6*sc, dot)
	}
	if st.Title != "" {
		titleFace, _ := opentype.NewFace(fc.fonts[0], &opentype.FaceOptions{Size: size * 0.86, DPI: 72, Hinting: font.HintingFull})
		w := font.MeasureString(titleFace, st.Title)
		d := font.Drawer{Dst: img, Src: image.NewUniform(mix(bg, fg, 0.55)), Face: titleFace,
			Dot: fixed.P(int(x0+winW/2-float64(w)/128), int(y0+bar/2+size*0.3))}
		d.DrawString(st.Title)
	}

	top := y0 + bar
	for ri, row := range s.Rows {
		y := top + float64(ri)*cellH
		x := x0 + pad
		for i := 0; i < len(row); {
			c := row[i]
			cfg, cbg := s.resolve(c, fg, bg)
			w := float64(c.Width) * cellW
			if c.Masked {
				// A rounded bar over the whole masked run.
				j := i
				run := 0.0
				for j < len(row) && row[j].Masked {
					run += float64(row[j].Width) * cellW
					j++
				}
				fillRoundRGBA(img, x+sc, y+cellH*0.2, run-2*sc, cellH*0.6, 5*sc, mix(bg, fg, 0.2))
				x += run
				i = j
				continue
			}
			if cbg != bg {
				draw.Draw(img, image.Rect(int(x), int(y), int(math.Ceil(x+w)), int(math.Ceil(y+cellH))), image.NewUniform(cbg), image.Point{}, draw.Src)
			}
			if c.Rune != ' ' {
				if face := fc.pick(c.Rune, c.Bold, c.Italic); face != nil {
					d := font.Drawer{Dst: img, Src: image.NewUniform(cfg), Face: face, Dot: fixed.P(int(x), int(y+baseline))}
					d.DrawString(string(c.Rune))
				} else {
					drawSymbol(img, c.Rune, x, y+baseline-ascent*0.36, cellW, cfg)
				}
			}
			if c.Under {
				draw.Draw(img, image.Rect(int(x), int(y+baseline+2*sc), int(x+w), int(y+baseline+3*sc)), image.NewUniform(cfg), image.Point{}, draw.Src)
			}
			x += w
			i++
		}
	}
	return img, nil
}

func (s *Screen) resolve(c Cell, fg, bg color.RGBA) (color.RGBA, color.RGBA) {
	conv := func(col Color, def color.RGBA) color.RGBA {
		switch col.Kind {
		case 1:
			p := s.Palette[col.Index%256]
			return color.RGBA{p[0], p[1], p[2], 255}
		case 2:
			return color.RGBA{col.R, col.G, col.B, 255}
		}
		return def
	}
	f, b := conv(c.Fg, fg), conv(c.Bg, bg)
	if c.Inverse {
		f, b = b, f
	}
	if c.Dim {
		f = mix(b, f, 0.6)
	}
	return f, b
}

func (fc *faces) pick(r rune, bold, italic bool) font.Face {
	k := 0
	if bold {
		k |= 1
	}
	if italic {
		k |= 2
	}
	if fc.fonts[k] != nil {
		if g, err := fc.fonts[k].GlyphIndex(&fc.buf, r); err == nil && g != 0 {
			return fc.faces[k]
		}
	}
	if g, err := fc.fonts[0].GlyphIndex(&fc.buf, r); err == nil && g != 0 {
		return fc.faces[0]
	}
	for _, b := range fc.backup {
		if _, ok := b.GlyphAdvance(r); ok {
			return b
		}
	}
	return nil
}

// drawSymbol draws the media symbols that coding agents print and that no
// macOS text font has, such as Claude Code's ⏺ and ⏵⏵. Other missing
// characters are left out.
func drawSymbol(dst *image.RGBA, r rune, x, cy, w float64, c color.RGBA) {
	// Draw in a small box around the symbol, in the box's own coordinates.
	s := w * 0.34
	box := image.Rect(int(x-1), int(cy-w), int(x+w+2), int(cy+w+1))
	z := vector.NewRasterizer(box.Dx(), box.Dy())
	cx := x + w/2 - float64(box.Min.X)
	cy -= float64(box.Min.Y)
	switch r {
	case '⏺', '●':
		const n = 32
		for i := 0; i <= n; i++ {
			a := 2 * math.Pi * float64(i) / n
			px, py := float32(cx+s*math.Cos(a)), float32(cy+s*math.Sin(a))
			if i == 0 {
				z.MoveTo(px, py)
			} else {
				z.LineTo(px, py)
			}
		}
	case '⏵', '▶':
		z.MoveTo(float32(cx-s*0.8), float32(cy-s))
		z.LineTo(float32(cx+s), float32(cy))
		z.LineTo(float32(cx-s*0.8), float32(cy+s))
	case '⏴', '◀':
		z.MoveTo(float32(cx+s*0.8), float32(cy-s))
		z.LineTo(float32(cx-s), float32(cy))
		z.LineTo(float32(cx+s*0.8), float32(cy+s))
	case '⏸':
		for _, bx := range []float64{cx - s*0.75, cx + s*0.25} {
			z.MoveTo(float32(bx), float32(cy-s))
			z.LineTo(float32(bx+s*0.5), float32(cy-s))
			z.LineTo(float32(bx+s*0.5), float32(cy+s))
			z.LineTo(float32(bx), float32(cy+s))
			z.ClosePath()
		}
	case '⏹', '■':
		z.MoveTo(float32(cx-s), float32(cy-s))
		z.LineTo(float32(cx+s), float32(cy-s))
		z.LineTo(float32(cx+s), float32(cy+s))
		z.LineTo(float32(cx-s), float32(cy+s))
	default:
		return
	}
	z.ClosePath()
	z.Draw(dst, box, image.NewUniform(c), image.Point{})
}

// loadFaces opens the font Rex uses, in four styles, and backup fonts.
func loadFaces(size float64) (*faces, error) {
	fc := &faces{}
	files := fontFiles()
	for k, path := range files {
		if path == "" {
			continue
		}
		f, err := parseFont(path)
		if err != nil {
			continue
		}
		fc.fonts[k] = f
		fc.faces[k], _ = opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	}
	if fc.fonts[0] == nil {
		f, err := parseFont("/System/Library/Fonts/Menlo.ttc")
		if err != nil {
			return nil, err
		}
		fc.fonts[0] = f
		fc.faces[0], _ = opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	}
	for k := 1; k < 4; k++ {
		if fc.faces[k] == nil {
			fc.fonts[k], fc.faces[k] = fc.fonts[0], fc.faces[0]
		}
	}
	for _, p := range []string{"/System/Library/Fonts/Menlo.ttc", "/System/Library/Fonts/Apple Symbols.ttf"} {
		if f, err := parseFont(p); err == nil {
			face, _ := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
			fc.backup = append(fc.backup, face)
		}
	}
	return fc, nil
}

func parseFont(path string) (*sfnt.Font, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.ToLower(path), ".ttc") {
		col, err := opentype.ParseCollection(b)
		if err != nil {
			return nil, err
		}
		return col.Font(0)
	}
	return opentype.Parse(b)
}

// fontFiles finds the files of the font Rex shows terminals in: regular,
// bold, italic and bold italic.
func fontFiles() [4]string {
	var out [4]string
	name := ""
	if b, err := exec.Command("defaults", "read", "com.superlogical.rex", "Workspace.terminalFontName").Output(); err == nil {
		name = strings.TrimSpace(string(b))
	}
	home, _ := os.UserHomeDir()
	dirs := []string{filepath.Join(home, "Library/Fonts"), "/Library/Fonts"}
	compact := strings.ReplaceAll(name, " ", "")
	candidates := []string{compact, strings.TrimSuffix(compact, "Mono"), "JetBrainsMono", "SF-Mono"}
	styles := [4][]string{{"Medium", "Regular"}, {"Bold"}, {"MediumItalic", "Italic"}, {"BoldItalic"}}
	for _, base := range candidates {
		if base == "" {
			continue
		}
		for k, names := range styles {
			for _, sty := range names {
				for _, dir := range append(dirs, "/System/Applications/Utilities/Terminal.app/Contents/Resources/Fonts") {
					for _, ext := range []string{".ttf", ".otf"} {
						p := filepath.Join(dir, base+"-"+sty+ext)
						if out[k] == "" {
							if _, err := os.Stat(p); err == nil {
								out[k] = p
							}
						}
					}
				}
			}
		}
		if out[0] != "" {
			return out
		}
		out = [4]string{}
	}
	return out
}

func rgb(c [3]uint8) color.RGBA { return color.RGBA{c[0], c[1], c[2], 255} }

func luma(c [3]uint8) float64 {
	return (0.2126*float64(c[0]) + 0.7152*float64(c[1]) + 0.0722*float64(c[2])) / 255
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	f := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return color.RGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 255}
}

// roundCoverage says how much of the pixel at (px, py) a rounded rectangle
// covers, with one pixel of smoothing at the edge.
func roundCoverage(px, py, x, y, w, h, r float64) float64 {
	cx := math.Max(x+r, math.Min(px, x+w-r))
	cy := math.Max(y+r, math.Min(py, y+h-r))
	d := math.Hypot(px-cx, py-cy) - r
	return math.Max(0, math.Min(1, 0.5-d))
}

func fillRound(dst *image.Alpha, x, y, w, h, r float64, a color.Alpha) {
	b := image.Rect(int(x)-1, int(y)-1, int(x+w)+2, int(y+h)+2).Intersect(dst.Bounds())
	for py := b.Min.Y; py < b.Max.Y; py++ {
		for px := b.Min.X; px < b.Max.X; px++ {
			cov := roundCoverage(float64(px)+0.5, float64(py)+0.5, x, y, w, h, r)
			if cov > 0 {
				v := uint8(float64(a.A) * cov)
				if v > dst.AlphaAt(px, py).A {
					dst.SetAlpha(px, py, color.Alpha{v})
				}
			}
		}
	}
}

func fillRoundRGBA(dst *image.RGBA, x, y, w, h, r float64, c color.RGBA) {
	b := image.Rect(int(x)-1, int(y)-1, int(x+w)+2, int(y+h)+2).Intersect(dst.Bounds())
	mask := image.NewAlpha(b)
	fillRound(mask, x, y, w, h, r, color.Alpha{255})
	draw.DrawMask(dst, b, image.NewUniform(c), image.Point{}, mask, b.Min, draw.Over)
}

func fillCircle(dst *image.RGBA, cx, cy, r float64, c color.RGBA) {
	fillRoundRGBA(dst, cx-r, cy-r, 2*r, 2*r, r, c)
}

// blur softens an alpha mask with three box blurs, which is close to a
// Gaussian blur.
func blur(m *image.Alpha, radius int) {
	if radius < 1 {
		return
	}
	w, h := m.Bounds().Dx(), m.Bounds().Dy()
	buf := make([]float64, w*h)
	for i := range buf {
		buf[i] = float64(m.Pix[i])
	}
	tmp := make([]float64, w*h)
	r := radius / 2
	for pass := 0; pass < 3; pass++ {
		boxPass(buf, tmp, w, h, r, true)
		boxPass(tmp, buf, w, h, r, false)
	}
	for i := range buf {
		m.Pix[i] = uint8(math.Max(0, math.Min(255, buf[i])))
	}
}

func boxPass(src, dst []float64, w, h, r int, horizontal bool) {
	n, lines := w, h
	if !horizontal {
		n, lines = h, w
	}
	idx := func(line, i int) int {
		if horizontal {
			return line*w + i
		}
		return i*w + line
	}
	size := float64(2*r + 1)
	for line := 0; line < lines; line++ {
		sum := 0.0
		for i := -r; i <= r; i++ {
			sum += src[idx(line, max(0, min(n-1, i)))]
		}
		for i := 0; i < n; i++ {
			dst[idx(line, i)] = sum / size
			sum += src[idx(line, min(n-1, i+r+1))] - src[idx(line, max(0, i-r))]
		}
	}
}
