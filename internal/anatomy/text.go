package anatomy

import (
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// Weight is a font weight the drawing uses. Names and code are in a mono
// font, as in the terminal; captions are in a sans.
type Weight int

const (
	MonoLight Weight = iota
	Mono
	MonoMedium
	MonoBold
	Sans
	SansMedium
	SansBold
)

// fontFiles lists, for each weight, files to try in turn: JetBrains Mono,
// which Rex users often have, then fonts every Mac has.
var fontFiles = map[Weight][]string{
	MonoLight:  {"~/Library/Fonts/JetBrainsMonoNerdFont-Light.ttf", "~/Library/Fonts/JetBrainsMono-Light.ttf", "/System/Library/Fonts/Menlo.ttc#0"},
	Mono:       {"~/Library/Fonts/JetBrainsMonoNerdFont-Regular.ttf", "~/Library/Fonts/JetBrainsMono-Regular.ttf", "/System/Library/Fonts/Menlo.ttc#0"},
	MonoMedium: {"~/Library/Fonts/JetBrainsMonoNerdFont-Medium.ttf", "~/Library/Fonts/JetBrainsMono-Medium.ttf", "/System/Library/Fonts/Menlo.ttc#0"},
	MonoBold:   {"~/Library/Fonts/JetBrainsMonoNerdFont-Bold.ttf", "~/Library/Fonts/JetBrainsMono-Bold.ttf", "/System/Library/Fonts/Menlo.ttc#1"},
	Sans:       {"/System/Library/Fonts/Avenir Next.ttc#7", "/System/Library/Fonts/Helvetica.ttc#0"},
	SansMedium: {"/System/Library/Fonts/Avenir Next.ttc#5", "/System/Library/Fonts/Helvetica.ttc#0"},
	SansBold:   {"/System/Library/Fonts/Avenir Next.ttc#2", "/System/Library/Fonts/Helvetica.ttc#1"},
}

type faceKey struct {
	w  Weight
	px int // size in tenths of a pixel
}

type maskKey struct {
	face     faceKey
	text     string
	tracking int
}

type mask struct {
	img    *image.Alpha
	dx, dy int // from the pen's start on the baseline to the mask's corner
	adv    float64
}

// Fonts loads fonts once, and keeps each size of each, and each piece of
// text drawn, for the next frame.
type Fonts struct {
	mu    sync.Mutex
	fonts map[Weight]*sfnt.Font
	faces map[faceKey]font.Face
	masks map[maskKey]*mask
}

func NewFonts() *Fonts {
	f := &Fonts{fonts: map[Weight]*sfnt.Font{}, faces: map[faceKey]font.Face{}, masks: map[maskKey]*mask{}}
	home, _ := os.UserHomeDir()
	for w, files := range fontFiles {
		for _, spec := range files {
			path, index := spec, 0
			if i := strings.LastIndex(spec, "#"); i >= 0 {
				path = spec[:i]
				index = int(spec[i+1] - '0')
			}
			if strings.HasPrefix(path, "~/") {
				path = filepath.Join(home, path[2:])
			}
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var fnt *sfnt.Font
			if strings.HasSuffix(path, ".ttc") {
				if c, err := sfnt.ParseCollection(data); err == nil {
					fnt, _ = c.Font(index)
				}
			} else {
				fnt, _ = sfnt.Parse(data)
			}
			if fnt != nil {
				f.fonts[w] = fnt
				break
			}
		}
	}
	return f
}

func (f *Fonts) face(k faceKey) font.Face {
	if face, ok := f.faces[k]; ok {
		return face
	}
	fnt := f.fonts[k.w]
	if fnt == nil {
		fnt = f.fonts[Mono]
	}
	if fnt == nil {
		return nil
	}
	face, err := opentype.NewFace(fnt, &opentype.FaceOptions{Size: float64(k.px) / 10, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil
	}
	f.faces[k] = face
	return face
}

// mask draws text once, in white, and keeps it.
func (f *Fonts) mask(w Weight, px float64, s string, tracking float64) *mask {
	k := maskKey{faceKey{w, int(px*10 + 0.5)}, s, int(tracking * 10)}
	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := f.masks[k]; ok {
		return m
	}
	face := f.face(k.face)
	m := &mask{}
	if face == nil {
		f.masks[k] = m
		return m
	}
	met := face.Metrics()
	asc, desc := met.Ascent.Ceil(), met.Descent.Ceil()
	adv := 0.0
	for _, c := range s {
		a, _ := face.GlyphAdvance(c)
		adv += float64(a)/64 + tracking
	}
	adv -= tracking
	m.adv = adv
	wpx := int(adv) + 4
	m.img = image.NewAlpha(image.Rect(0, 0, max(1, wpx), asc+desc+2))
	m.dx, m.dy = -1, -asc-1
	d := font.Drawer{Dst: m.img, Src: image.Opaque, Face: face, Dot: fixed.P(1, asc+1)}
	for _, c := range s {
		d.DrawString(string(c))
		d.Dot.X += fixed.Int26_6(tracking * 64)
	}
	if len(f.masks) > 4000 {
		f.masks = map[maskKey]*mask{}
	}
	f.masks[k] = m
	return m
}

// Measure is the width text takes.
func (f *Fonts) Measure(w Weight, px float64, s string, tracking float64) float64 {
	return f.mask(w, px, s, tracking).adv
}

// Text draws text with its baseline at y, starting at x, and returns its
// width.
func (r *Raster) Text(f *Fonts, w Weight, px float64, x, y float64, s string, c screen.RGB, a float64, tracking float64) float64 {
	m := f.mask(w, px, s, tracking)
	if m.img == nil || a <= 0 {
		return m.adv
	}
	at := image.Pt(int(x+0.5)+m.dx, int(y+0.5)+m.dy)
	draw.DrawMask(r.Img, m.img.Rect.Add(at), image.NewUniform(rgba(c, a)), image.Point{}, m.img, image.Point{}, draw.Over)
	return m.adv
}

// Fit cuts text with an ellipsis to fit width.
func (f *Fonts) Fit(w Weight, px float64, s string, width float64) string {
	if f.Measure(w, px, s, 0) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		if t := string(r) + "…"; f.Measure(w, px, t, 0) <= width {
			return t
		}
	}
	return ""
}
