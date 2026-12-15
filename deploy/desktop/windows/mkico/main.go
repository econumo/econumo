// Command mkico turns the app's square PNG icon into the Windows .ico the
// NSIS installer needs (the exe gets its icon from go-winres instead) and,
// optionally, the installer's 164x314 welcome/finish sidebar bitmap. With
// -logos it writes the three PNG logos the MSIX manifest names instead.
// Usage: go run ./deploy/desktop/windows/mkico <in.png> <out.ico> [<sidebar.bmp>]
//
//	go run ./deploy/desktop/windows/mkico -logos <in.png> <out-dir>
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
)

// Small sizes are 32-bit DIBs, which every reader accepts; 256 is PNG, the
// only form Windows stores that size in.
var sizes = []int{16, 24, 32, 48, 64, 256}

// logos are the MSIX manifest's Logo, Square150x150Logo and Square44x44Logo.
var logos = []struct {
	name string
	size int
}{{"StoreLogo.png", 50}, {"Square150x150Logo.png", 150}, {"Square44x44Logo.png", 44}}

func main() {
	var err error
	switch {
	case len(os.Args) == 4 && os.Args[1] == "-logos":
		err = writeLogos(os.Args[2], os.Args[3])
	case len(os.Args) == 3 || len(os.Args) == 4:
		err = run(os.Args[1], os.Args[2], os.Args[3:]...)
	default:
		fmt.Fprintln(os.Stderr, "usage: mkico <in.png> <out.ico> [<sidebar.bmp>]\n       mkico -logos <in.png> <out-dir>")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkico:", err)
		os.Exit(1)
	}
}

func decode(in string) (image.Image, error) {
	f, err := os.Open(in)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func writeLogos(in, dir string) error {
	src, err := decode(in)
	if err != nil {
		return err
	}
	if b := src.Bounds(); b.Dx() != b.Dy() || b.Dx() < 150 {
		return fmt.Errorf("need a square icon of at least 150 px, got %dx%d", b.Dx(), b.Dy())
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, l := range logos {
		var buf bytes.Buffer
		if err := png.Encode(&buf, scale(src, l.size)); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, l.name), buf.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func run(in, out string, sidebarOut ...string) error {
	src, err := decode(in)
	if err != nil {
		return err
	}
	ico, err := encode(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, ico, 0o644); err != nil {
		return err
	}
	for _, path := range sidebarOut {
		if err := os.WriteFile(path, sidebar(src), 0o644); err != nil {
			return err
		}
	}
	return nil
}

const (
	sidebarW, sidebarH = 164, 314 // MUI_WELCOMEFINISHPAGE_BITMAP size at 100% scale
	sidebarIcon        = 96
	sidebarIconTop     = 48
)

// sidebar is a 24-bit BMP: white, with the icon centred near the top (NSIS
// stretches nothing at 100% scale and needs no alpha).
func sidebar(src image.Image) []byte {
	icon := scale(src, sidebarIcon)
	rowSize := (sidebarW*3 + 3) &^ 3
	var out bytes.Buffer
	le := binary.LittleEndian
	pixels := rowSize * sidebarH
	_ = binary.Write(&out, le, struct {
		Magic          [2]byte
		Size           uint32
		Reserved       uint32
		Offset, Header uint32
		W, H           int32
		Planes, BPP    uint16
		Compression    uint32
		ImageSize      uint32
		XPPM, YPPM     int32
		Used, Imp      uint32
	}{[2]byte{'B', 'M'}, uint32(54 + pixels), 0, 54, 40, sidebarW, sidebarH, 1, 24, 0, uint32(pixels), 2835, 2835, 0, 0})
	left := (sidebarW - sidebarIcon) / 2
	row := make([]byte, rowSize)
	for y := sidebarH - 1; y >= 0; y-- {
		for x := 0; x < sidebarW; x++ {
			r, g, b := 255, 255, 255
			if ix, iy := x-left, y-sidebarIconTop; ix >= 0 && iy >= 0 && ix < sidebarIcon && iy < sidebarIcon {
				c := icon.NRGBAAt(ix, iy)
				a := int(c.A)
				r = (int(c.R)*a + 255*(255-a)) / 255
				g = (int(c.G)*a + 255*(255-a)) / 255
				b = (int(c.B)*a + 255*(255-a)) / 255
			}
			row[x*3], row[x*3+1], row[x*3+2] = byte(b), byte(g), byte(r)
		}
		out.Write(row)
	}
	return out.Bytes()
}

func encode(src image.Image) ([]byte, error) {
	b := src.Bounds()
	if b.Dx() != b.Dy() || b.Dx() < 256 {
		return nil, fmt.Errorf("need a square icon of at least 256 px, got %dx%d", b.Dx(), b.Dy())
	}
	images := make([][]byte, len(sizes))
	for i, s := range sizes {
		img := scale(src, s)
		if s == 256 {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return nil, err
			}
			images[i] = buf.Bytes()
		} else {
			images[i] = dib(img)
		}
	}
	var out bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&out, le, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		dim := byte(s) // 256 is written as 0
		_ = binary.Write(&out, le, struct {
			W, H, Colors, Reserved byte
			Planes, BPP            uint16
			Size, Offset           uint32
		}{dim, dim, 0, 0, 1, 32, uint32(len(images[i])), uint32(offset)})
		offset += len(images[i])
	}
	for _, img := range images {
		out.Write(img)
	}
	return out.Bytes(), nil
}

// scale box-filters src down to s x s, averaging premultiplied colour.
func scale(src image.Image, s int) *image.NRGBA {
	b := src.Bounds()
	n := b.Dx()
	dst := image.NewNRGBA(image.Rect(0, 0, s, s))
	for y := 0; y < s; y++ {
		y0, y1 := b.Min.Y+y*n/s, b.Min.Y+(y+1)*n/s
		for x := 0; x < s; x++ {
			x0, x1 := b.Min.X+x*n/s, b.Min.X+(x+1)*n/s
			var r, g, bl, a, cnt uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					r, g, bl, a = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca)
					cnt++
				}
			}
			i := dst.PixOffset(x, y)
			if a == 0 {
				continue
			}
			dst.Pix[i+0] = uint8(r * 0xff / a)
			dst.Pix[i+1] = uint8(g * 0xff / a)
			dst.Pix[i+2] = uint8(bl * 0xff / a)
			dst.Pix[i+3] = uint8(a / cnt >> 8)
		}
	}
	return dst
}

// dib is an icon-style BMP: BITMAPINFOHEADER with doubled height, bottom-up
// BGRA rows, then an all-zero AND mask (alpha carries the transparency).
func dib(img *image.NRGBA) []byte {
	s := img.Bounds().Dx()
	maskRow := ((s + 31) / 32) * 4
	var out bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&out, le, struct {
		Size                   uint32
		W, H                   int32
		Planes, BPP            uint16
		Compression, ImageSize uint32
		XPPM, YPPM             int32
		Used, Important        uint32
	}{40, int32(s), int32(2 * s), 1, 32, 0, uint32(s*s*4 + maskRow*s), 0, 0, 0, 0})
	for y := s - 1; y >= 0; y-- {
		for x := 0; x < s; x++ {
			i := img.PixOffset(x, y)
			out.Write([]byte{img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]})
		}
	}
	out.Write(make([]byte, maskRow*s))
	return out.Bytes()
}
