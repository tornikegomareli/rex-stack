package anatomy

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"math"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// kitty sends a picture to the terminal with the kitty graphics protocol.
// Rex shows such a picture through placeholder cells, and redraws a whole
// image for any change to it, so the picture goes as tiles of a few cells,
// each an image of its own: a dot that moves costs the tiles it crosses, not
// the picture.
type kitty struct {
	base  uint32
	tiles []tile
	cols  int // the area the tiles cover
	rows  int
	w, h  int // the picture's size in pixels
	buf   bytes.Buffer
	z     *zlib.Writer
	row   []byte
}

// tile is one image: the cells it shows in, relative to the area, and its
// pixels in the picture.
type tile struct {
	id    uint32
	cells screen.Rect
	px    image.Rectangle
}

// Tile sizes in cells.
const tileCols, tileRows = 4, 2

func newKitty(base uint32) *kitty {
	k := &kitty{base: base}
	k.z, _ = zlib.NewWriterLevel(io.Discard, zlib.BestSpeed)
	return k
}

// fit cuts a picture of w by h pixels, shown over cols by rows cells, into
// tiles.
func (k *kitty) fit(w, h, cols, rows int) {
	if k.w == w && k.h == h && k.cols == cols && k.rows == rows {
		return
	}
	k.w, k.h, k.cols, k.rows = w, h, cols, rows
	k.tiles = k.tiles[:0]
	cw, ch := float64(w)/float64(cols), float64(h)/float64(rows)
	edge := func(cell int, size float64) int { return int(math.Round(float64(cell) * size)) }
	for y := 0; y < rows; y += tileRows {
		for x := 0; x < cols; x += tileCols {
			c := screen.Rect{X: x, Y: y, W: min(tileCols, cols-x), H: min(tileRows, rows-y)}
			px := image.Rect(edge(c.X, cw), edge(c.Y, ch), edge(c.X+c.W, cw), edge(c.Y+c.H, ch))
			k.tiles = append(k.tiles, tile{id: k.base + uint32(len(k.tiles)), cells: c, px: px})
		}
	}
}

// Place puts each tile's placeholders on the canvas, in area.
func (k *kitty) Place(c *screen.Canvas, area screen.Rect) {
	for _, t := range k.tiles {
		c.Image(screen.Rect{X: area.X + t.cells.X, Y: area.Y + t.cells.Y, W: t.cells.W, H: t.cells.H}, t.id)
	}
}

// chunk is how much base64 one escape sequence carries.
const chunk = 4096

// send writes the escape sequences for keys and the pixels of rect of img,
// compressed and cut in chunks.
func (k *kitty) send(out *bytes.Buffer, keys string, img *image.RGBA, rect image.Rectangle) {
	k.buf.Reset()
	k.z.Reset(&k.buf)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		o := img.PixOffset(rect.Min.X, y)
		k.z.Write(img.Pix[o : o+rect.Dx()*4])
	}
	k.z.Close()
	data := base64.StdEncoding.EncodeToString(k.buf.Bytes())
	for at := 0; at < len(data); at += chunk {
		end := min(at+chunk, len(data))
		more := 0
		if end < len(data) {
			more = 1
		}
		out.WriteString("\x1b_G")
		if at == 0 {
			out.WriteString(keys)
			fmt.Fprintf(out, ",f=32,o=z,s=%d,v=%d,q=2,m=%d;", rect.Dx(), rect.Dy(), more)
		} else {
			fmt.Fprintf(out, "m=%d;", more)
		}
		out.WriteString(data[at:end])
		out.WriteString("\x1b\\")
	}
}

// Full sends every tile of the picture, and places each over its cells.
func (k *kitty) Full(out *bytes.Buffer, img *image.RGBA, cols, rows int) {
	k.fit(img.Rect.Dx(), img.Rect.Dy(), cols, rows)
	for _, t := range k.tiles {
		if t.px.Empty() {
			continue
		}
		k.send(out, fmt.Sprintf("a=t,i=%d", t.id), img, t.px)
		fmt.Fprintf(out, "\x1b_Ga=p,U=1,i=%d,p=1,c=%d,r=%d,q=2\x1b\\", t.id, t.cells.W, t.cells.H)
	}
}

// Patch sends the pixels in rects to the tiles they cover: one edit for each
// tile, of the part of it that changed.
func (k *kitty) Patch(out *bytes.Buffer, img *image.RGBA, rects []image.Rectangle) {
	for _, t := range k.tiles {
		var u image.Rectangle
		for _, r := range rects {
			if i := r.Intersect(t.px); !i.Empty() {
				u = u.Union(i)
			}
		}
		if u.Empty() {
			continue
		}
		k.send(out, fmt.Sprintf("a=f,i=%d,r=1,x=%d,y=%d", t.id, u.Min.X-t.px.Min.X, u.Min.Y-t.px.Min.Y), img, u)
	}
}

// Delete removes the pictures, so none stays in the terminal after the view
// closes.
func (k *kitty) Delete(out io.Writer) {
	for _, t := range k.tiles {
		fmt.Fprintf(out, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", t.id)
	}
}
