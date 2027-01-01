package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

type iconSpec struct {
	name   string
	accent color.NRGBA
}

var (
	colorFill   = color.NRGBA{R: 0x10, G: 0x10, B: 0x12, A: 0xFF}
	colorBorder = color.NRGBA{R: 0x30, G: 0x30, B: 0x35, A: 0xFF}
	colorMark   = color.NRGBA{R: 0xFA, G: 0x47, B: 0x26, A: 0xFF}

	iconSizes = []int{16, 24, 32}

	iconSpecs = []iconSpec{
		{name: "idle.ico", accent: color.NRGBA{R: 0x8B, G: 0x8B, B: 0x8D, A: 0xFF}},
		{name: "connected.ico", accent: color.NRGBA{R: 0x32, G: 0xD5, B: 0x83, A: 0xFF}},
		{name: "syncing.ico", accent: color.NRGBA{R: 0xFA, G: 0x47, B: 0x26, A: 0xFF}},
		{name: "unpaired.ico", accent: color.NRGBA{R: 0xF5, G: 0xB8, B: 0x3D, A: 0xFF}},
		{name: "error.ico", accent: color.NRGBA{R: 0xE8, G: 0x40, B: 0x57, A: 0xFF}},
	}
)

func main() {
	outDir := filepath.Join("internal", "tray", "icons")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fatalf("create output dir %s: %v", outDir, err)
	}

	for _, spec := range iconSpecs {
		data, err := buildICO(spec.accent, iconSizes)
		if err != nil {
			fatalf("build %s: %v", spec.name, err)
		}
		outPath := filepath.Join(outDir, spec.name)
		if err := os.WriteFile(outPath, data, 0o644); err != nil {
			fatalf("write %s: %v", outPath, err)
		}
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func buildICO(accent color.NRGBA, sizes []int) ([]byte, error) {
	pngs := make([][]byte, len(sizes))
	for i, size := range sizes {
		var buf bytes.Buffer
		img := renderIcon(size, accent)
		if err := png.Encode(&buf, img); err != nil {
			return nil, fmt.Errorf("encode %dx%d png: %w", size, size, err)
		}
		pngs[i] = buf.Bytes()
	}

	var out bytes.Buffer
	// ICONDIR header: reserved (0), type (1 = icon), image count.
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, size := range sizes {
		payloadLen := uint32(len(pngs[i]))
		out.WriteByte(byte(size))
		out.WriteByte(byte(size))
		out.WriteByte(0) // ColorCount
		out.WriteByte(0) // Reserved
		_ = binary.Write(&out, binary.LittleEndian, uint16(1))  // Planes
		_ = binary.Write(&out, binary.LittleEndian, uint16(32)) // BitCount
		_ = binary.Write(&out, binary.LittleEndian, payloadLen)
		_ = binary.Write(&out, binary.LittleEndian, offset)
		offset += payloadLen
	}

	for _, payload := range pngs {
		out.Write(payload)
	}
	return out.Bytes(), nil
}

func renderIcon(size int, accent color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	radius := max(2, (size+2)/5)

	for y := range size {
		for x := range size {
			if !inRoundedRect(x, y, size, radius) {
				continue
			}
			if isBorderPixel(x, y, size, radius) {
				img.SetNRGBA(x, y, colorBorder)
			} else {
				img.SetNRGBA(x, y, colorFill)
			}
		}
	}

	barH := max(2, size/8)
	barX0 := max(2, size/6)
	barX1 := size - 1 - barX0
	barY1 := size - 2
	barY0 := barY1 - barH + 1
	fillRect(img, barX0, barY0, barX1, barY1, accent)

	stroke := max(2, size/8)
	markX0 := max(3, size/4)
	markX1 := size - 1 - markX0
	markY0 := max(3, size/5)
	markY1 := barY0 - max(2, size/12)
	midY0 := markY0 + (markY1-markY0+1-stroke)/2
	midY1 := midY0 + stroke - 1
	midX1 := markX1 - stroke/2

	// Estral geometric "E" mark.
	fillRect(img, markX0, markY0, markX0+stroke-1, markY1, colorMark)
	fillRect(img, markX0, markY0, markX1, markY0+stroke-1, colorMark)
	fillRect(img, markX0, midY0, midX1, midY1, colorMark)
	fillRect(img, markX0, markY1-stroke+1, markX1, markY1, colorMark)

	return img
}

func inRoundedRect(x, y, size, radius int) bool {
	if x < 0 || y < 0 || x >= size || y >= size {
		return false
	}
	dx := max(0, max(radius-x, x-(size-1-radius)))
	dy := max(0, max(radius-y, y-(size-1-radius)))
	return dx*dx+dy*dy <= radius*radius
}

func isBorderPixel(x, y, size, radius int) bool {
	return !inRoundedRect(x-1, y, size, radius) ||
		!inRoundedRect(x+1, y, size, radius) ||
		!inRoundedRect(x, y-1, size, radius) ||
		!inRoundedRect(x, y+1, size, radius)
}

func fillRect(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if img.NRGBAAt(x, y) == colorFill {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}
