// Package pictures makes uploaded pictures safe and small before they are stored: PNG, JPG and WebP
// files are decoded, scaled down and written again (so nothing but the picture is kept, not where a
// photo was taken), and an SVG is rebuilt from the shapes it draws (svg.go).
package pictures

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"runtime/debug"

	"golang.org/x/image/webp"
)

// maxDecoded is about the most memory one picture may take while it is read. The dashboard may have
// 512 MB in all, and a file of a few kilobytes can claim to be any size. A 24-megapixel photo fits.
const maxDecoded = 200 << 20

// maxSide is the longest side taken. Whole rows are held beside the picture, so in one that is very
// wide and not high each row would be as large as all of it. It is also the longest a WebP can be.
const maxSide = 16384

// maxScans is the most passes a JPG may be stored in. Each one can take as long to read as the whole
// picture, and photos use about ten.
const maxScans = 100

// Error says, for the person who uploaded it, why a file can't be used.
type Error string

func (e Error) Error() string { return string(e) }

var (
	errUnread = Error("This picture couldn’t be read. Save it again as a PNG or JPG, and upload that")
	errPixels = Error("This picture has too many pixels. Save a smaller copy, up to about 4000 by 3000")
	errSide   = Error("This picture is too wide or too high. Save a smaller copy, up to about 4000 by 3000")
)

// Picture is a picture ready to store.
type Picture struct {
	MIME          string
	Bytes         []byte
	Width, Height int
}

var turn = make(chan struct{}, 1)

// Turn waits until no other picture is being made: two large ones at once would be most of the server's
// memory. Take it before reading an upload, so those that wait hold nothing. done lets the next one go,
// after giving back the memory this one took, which the next would otherwise come on top of.
func Turn(ctx context.Context) (done func(), err error) {
	select {
	case turn <- struct{}{}:
		return func() {
			debug.FreeOSMemory()
			<-turn
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Icon fits a picture inside size by size pixels and returns a PNG, see-through where it was.
func Icon(mime string, body []byte, size int) (Picture, error) {
	return fit(mime, body, size, func(out *bytes.Buffer, img *image.RGBA) (string, error) {
		return "image/png", (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(out, img)
	})
}

// Photo fits a picture inside size by size pixels and returns a JPG, white where it was see-through.
func Photo(mime string, body []byte, size int) (Picture, error) {
	return fit(mime, body, size, func(out *bytes.Buffer, img *image.RGBA) (string, error) {
		flat := image.NewRGBA(img.Rect)
		draw.Draw(flat, flat.Rect, image.White, image.Point{}, draw.Src)
		draw.Draw(flat, flat.Rect, img, image.Point{}, draw.Over)
		return "image/jpeg", jpeg.Encode(out, flat, &jpeg.Options{Quality: 82})
	})
}

func fit(mime string, body []byte, size int, encode func(*bytes.Buffer, *image.RGBA) (string, error)) (Picture, error) {
	img, turn, err := decode(mime, body)
	if err != nil {
		return Picture{}, err
	}
	small := turned(shrink(img, size), turn)
	var out bytes.Buffer
	kind, err := encode(&out, small)
	if err != nil {
		return Picture{}, err
	}
	return Picture{MIME: kind, Bytes: out.Bytes(), Width: small.Rect.Dx(), Height: small.Rect.Dy()}, nil
}

// decode reads the picture, after checking from its header that it fits in memory. turn is how the
// camera was held (EXIF orientation, 1 to 8).
func decode(mime string, body []byte) (img image.Image, turn int, err error) {
	type reader struct {
		config func() (image.Config, error)
		image  func() (image.Image, error)
	}
	src := func() *bytes.Reader { return bytes.NewReader(body) }
	// What the decoder holds at once, at worst: the picture as it is read and the one it returns.
	perPixel := 8
	turn = 1
	var r reader
	var progressive bool
	switch mime {
	case "image/png":
		r = reader{func() (image.Config, error) { return png.DecodeConfig(src()) }, func() (image.Image, error) { return png.Decode(src()) }}
	case "image/jpeg":
		if bytes.Count(body, []byte{0xff, 0xda}) > maxScans {
			return nil, 1, errUnread
		}
		r = reader{func() (image.Config, error) { return jpeg.DecodeConfig(src()) }, func() (image.Image, error) { return jpeg.Decode(src()) }}
		turn = jpegTurn(body)
		// A progressive one also holds its coefficients until the end. The decoder finds that marker
		// past stray bytes and padding, so the file counts as one wherever the two bytes are.
		progressive = bytes.Contains(body, []byte{0xff, 0xc2})
	case "image/webp":
		r = reader{func() (image.Config, error) { return webp.DecodeConfig(src()) }, func() (image.Image, error) { return webp.Decode(src()) }}
	default:
		return nil, 1, errUnread
	}
	cfg, err := r.config()
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, 1, errUnread
	}
	switch {
	case progressive && (cfg.ColorModel == color.CMYKModel || cfg.ColorModel == color.RGBAModel):
		perPixel = 24
	case progressive:
		perPixel = 15
	case mime == "image/png":
		perPixel = 4
		switch cfg.ColorModel {
		case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
			perPixel = 8
		}
		// An interlaced one is put together from seven smaller pictures. The header comes first in
		// every PNG, and this is its last byte.
		if body[28] != 0 {
			perPixel *= 2
		}
	}
	if max(cfg.Width, cfg.Height) > maxSide {
		return nil, 1, errSide
	}
	if int64(cfg.Width)*int64(cfg.Height) > int64(maxDecoded/perPixel) {
		return nil, 1, errPixels
	}
	if img, err = r.image(); err != nil || img.Bounds().Empty() {
		return nil, 1, errUnread
	}
	return img, turn, nil
}

// shrink scales a picture down to fit size by size, averaging the pixels each new one covers. It
// never makes one larger. It reads a row at a time, so it needs no second copy of a large photo.
func shrink(src image.Image, size int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	w, h := sw, sh
	if long := max(sw, sh); long > size {
		w, h = max(1, (sw*size+long/2)/long), max(1, (sh*size+long/2)/long)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == sw && h == sh {
		draw.Draw(out, out.Rect, src, b.Min, draw.Src)
		return out
	}
	row := image.NewRGBA(image.Rect(0, 0, sw, 1))
	across := make([]float64, w*4) // one source row, averaged across
	sum := make([]float64, w*4)    // the rows of the output row being made
	xScale, yScale := float64(sw)/float64(w), float64(sh)/float64(h)
	y := 0
	bottom := yScale
	write := func() {
		for i, v := range sum {
			out.Pix[y*out.Stride+i] = uint8(min(255, v/(xScale*yScale)+.5))
		}
		clear(sum)
	}
	for sy := range sh {
		draw.Draw(row, row.Rect, src, image.Pt(b.Min.X, b.Min.Y+sy), draw.Src)
		clear(across)
		for x := range w {
			left, right := float64(x)*xScale, float64(x+1)*xScale
			for sx := int(left); sx < sw && float64(sx) < right; sx++ {
				part := min(right, float64(sx+1)) - max(left, float64(sx))
				for c := range 4 {
					across[x*4+c] += part * float64(row.Pix[sx*4+c])
				}
			}
		}
		// This row belongs to the output row above its bottom edge, and the rest of it to the next.
		part := min(1, bottom-float64(sy))
		for i, v := range across {
			sum[i] += part * v
		}
		if float64(sy+1) >= bottom && y < h-1 {
			write()
			y++
			bottom = float64(y+1) * yScale
			for i, v := range across {
				sum[i] += (1 - part) * v
			}
		}
	}
	write()
	return out
}

// turned puts a photo upright. The eight ways a camera can be held are a swap of the axes and a
// mirror of either.
func turned(src *image.RGBA, turn int) *image.RGBA {
	if turn < 2 || turn > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	ow, oh := w, h
	if turn >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := range h {
		for x := range w {
			dx, dy := x, y
			switch turn {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(dx, dy):][:4], src.Pix[src.PixOffset(x, y):][:4])
		}
	}
	return out
}

// jpegTurn reads the EXIF orientation from what comes before the picture itself, 1 when there is none.
func jpegTurn(b []byte) int {
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		marker := b[i+1]
		if marker == 0xff { // padding
			i++
			continue
		}
		if marker == 0xda || marker == 0xd9 {
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		if marker == 0xe1 {
			if t := exifTurn(b[i+4 : i+2+n]); t != 0 {
				return t
			}
		}
		i += 2 + n
	}
	return 1
}

func exifTurn(b []byte) int {
	if len(b) < 14 || string(b[:6]) != "Exif\x00\x00" {
		return 0
	}
	b = b[6:]
	var order binary.ByteOrder = binary.LittleEndian
	if string(b[:2]) == "MM" {
		order = binary.BigEndian
	}
	at := int64(order.Uint32(b[4:]))
	if at+2 > int64(len(b)) {
		return 0
	}
	entries := b[at+2:]
	for i := 0; i < int(order.Uint16(b[at:])) && len(entries) >= 12; i, entries = i+1, entries[12:] {
		if order.Uint16(entries) == 0x0112 {
			if t := int(order.Uint16(entries[8:])); t >= 1 && t <= 8 {
				return t
			}
			return 0
		}
	}
	return 0
}
