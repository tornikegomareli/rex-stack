package anatomy

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"io"
)

// kitty sends a picture to the terminal with the kitty graphics protocol.
// Rex shows such a picture through placeholder cells. The first frame goes
// whole; later frames send only the rectangles that changed, as edits of the
// picture in place.
type kitty struct {
	id         uint32
	w, h       int
	cols, rows int
	sent       bool
	buf        bytes.Buffer
	z          *zlib.Writer
}

func newKitty(id uint32) *kitty {
	k := &kitty{id: id}
	k.z, _ = zlib.NewWriterLevel(io.Discard, zlib.BestSpeed)
	return k
}

// chunk is how much base64 one escape sequence carries.
const chunk = 4096

// send writes the escape sequences for keys and the pixels of rect of img,
// compressed and cut in chunks.
func (k *kitty) send(out *bytes.Buffer, keys string, img *image.RGBA, rect image.Rectangle) {
	k.buf.Reset()
	k.z.Reset(&k.buf)
	row := make([]byte, 0, rect.Dx()*4)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		o := img.PixOffset(rect.Min.X, y)
		row = append(row[:0], img.Pix[o:o+rect.Dx()*4]...)
		k.z.Write(row)
	}
	k.z.Close()
	data := base64.StdEncoding.EncodeToString(k.buf.Bytes())
	for at := 0; at < len(data) || at == 0; at += chunk {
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
		if len(data) == 0 {
			break
		}
	}
}

// Full sends the whole picture, and places it over cols by rows cells.
func (k *kitty) Full(out *bytes.Buffer, img *image.RGBA, cols, rows int) {
	k.send(out, fmt.Sprintf("a=t,i=%d", k.id), img, img.Rect)
	fmt.Fprintf(out, "\x1b_Ga=p,U=1,i=%d,p=1,c=%d,r=%d,q=2\x1b\\", k.id, cols, rows)
	k.w, k.h, k.cols, k.rows, k.sent = img.Rect.Dx(), img.Rect.Dy(), cols, rows, true
}

// Patch sends the pixels of rect, which replace those in the picture shown.
func (k *kitty) Patch(out *bytes.Buffer, img *image.RGBA, rect image.Rectangle) {
	rect = rect.Intersect(img.Rect)
	if rect.Empty() {
		return
	}
	k.send(out, fmt.Sprintf("a=f,i=%d,r=1,x=%d,y=%d", k.id, rect.Min.X, rect.Min.Y), img, rect)
}

// Delete removes the picture, so it does not stay in the terminal after the
// view closes.
func (k *kitty) Delete(out io.Writer) {
	fmt.Fprintf(out, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", k.id)
}
