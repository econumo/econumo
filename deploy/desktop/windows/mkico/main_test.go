package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestEncode_DirectoryPointsAtEachImage(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "..", "..", "web", "public", "icons", "android-chrome-512x512.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	ico, err := encode(src)
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	if le.Uint16(ico[0:]) != 0 || le.Uint16(ico[2:]) != 1 || int(le.Uint16(ico[4:])) != len(sizes) {
		t.Fatalf("bad header % x", ico[:6])
	}
	for i, s := range sizes {
		e := ico[6+16*i:]
		size, offset := le.Uint32(e[8:]), le.Uint32(e[12:])
		if int(offset+size) > len(ico) {
			t.Fatalf("entry %d runs past the file", i)
		}
		data := ico[offset : offset+size]
		if s == 256 {
			if e[0] != 0 || !bytes.HasPrefix(data, []byte("\x89PNG")) {
				t.Fatalf("256 entry is not a PNG with width 0")
			}
			continue
		}
		if int(e[0]) != s || le.Uint32(data) != 40 || int32(le.Uint32(data[8:])) != int32(2*s) {
			t.Fatalf("entry %d (%d px) has a bad DIB header", i, s)
		}
	}
}

func TestEncode_RefusesANonSquareIcon(t *testing.T) {
	if _, err := encode(image.NewNRGBA(image.Rect(0, 0, 300, 256))); err == nil {
		t.Fatal("accepted a non-square icon")
	}
}

func TestScale_KeepsOpaqueColourAndTransparency(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 128; x++ {
			src.Set(x, y, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	got := scale(src, 16)
	if c := got.NRGBAAt(2, 2); c != (color.NRGBA{R: 200, G: 100, B: 50, A: 255}) {
		t.Fatalf("opaque half became %v", c)
	}
	if c := got.NRGBAAt(12, 2); c.A != 0 {
		t.Fatalf("transparent half became %v", c)
	}
}

func TestSidebar_IsA164x314BitmapWithTheIconOnWhite(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			src.Set(x, y, color.NRGBA{R: 255, G: 200, A: 255})
		}
	}
	bmp := sidebar(src)
	le := binary.LittleEndian
	if string(bmp[:2]) != "BM" || int(le.Uint32(bmp[2:])) != len(bmp) {
		t.Fatalf("bad file header")
	}
	if w, h := int32(le.Uint32(bmp[18:])), int32(le.Uint32(bmp[22:])); w != sidebarW || h != sidebarH {
		t.Fatalf("size %dx%d", w, h)
	}
	rowSize := (sidebarW*3 + 3) &^ 3
	pixel := func(x, y int) [3]byte { // y from the top
		i := 54 + (sidebarH-1-y)*rowSize + x*3
		return [3]byte{bmp[i], bmp[i+1], bmp[i+2]}
	}
	if p := pixel(2, 2); p != [3]byte{255, 255, 255} {
		t.Fatalf("corner is %v, want white", p)
	}
	if p := pixel(sidebarW/2, sidebarIconTop+sidebarIcon/2); p != [3]byte{0, 200, 255} {
		t.Fatalf("icon centre is %v (BGR), want the icon colour", p)
	}
}

func TestWriteLogos_WritesEachLogoAtItsSize(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join("..", "..", "..", "..", "web", "public", "icons", "android-chrome-512x512.png")
	if err := writeLogos(in, dir); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"StoreLogo.png": 50, "Square150x150Logo.png": 150, "Square44x44Logo.png": 44}
	for name, size := range want {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
			t.Errorf("%s is %dx%d, want %dx%d", name, b.Dx(), b.Dy(), size, size)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want) {
		t.Errorf("wrote %d files, want %d", len(entries), len(want))
	}
}
