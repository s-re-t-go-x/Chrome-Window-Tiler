package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf16"
)

const (
	appVersionStr = "3.0.0"
)

var (
	appVersionNums = [4]uint16{3, 0, 0, 0}
	colBlue        = color.NRGBA{R: 0x01, G: 0x44, B: 0xE9, A: 0xFF} // #0144E9
	colWhite       = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF} // #FFFFFF
	colYellow      = color.NRGBA{R: 0xFD, G: 0xC8, B: 0x1C, A: 0xFF} // #FDC81C
)

type roundedRect struct {
	x, y, w, h, r float64
	col           color.NRGBA
}

// Unified 64x64 logical icon geometry.
var iconShapes = []roundedRect{
	{x: 2, y: 2, w: 60, h: 60, r: 14.5, col: colBlue},   // Outer cobalt squircle
	{x: 10, y: 11, w: 16, h: 42, r: 4, col: colWhite},  // Left anchor pane
	{x: 30, y: 11, w: 24, h: 17, r: 4, col: colYellow}, // Top-right accent pane
	{x: 30, y: 32, w: 24, h: 21, r: 4, col: colWhite},  // Bottom-right pane
}

func sdRoundedBox(px, py float64, r roundedRect) float64 {
	cx := r.x + r.w*0.5
	cy := r.y + r.h*0.5
	bx := r.w*0.5 - r.r
	by := r.h*0.5 - r.r
	qx := math.Abs(px-cx) - bx
	qy := math.Abs(py-cy) - by
	dx := math.Max(qx, 0)
	dy := math.Max(qy, 0)
	return math.Hypot(dx, dy) + math.Min(math.Max(qx, qy), 0) - r.r
}

func renderIconImage(size int) *image.NRGBA {
	const ss = 8
	const invSamples = 1.0 / float64(ss*ss)

	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := 64.0 / float64(size)

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var accR, accG, accB, accA float64
			for sy := 0; sy < ss; sy++ {
				ly := (float64(py) + (float64(sy)+0.5)/float64(ss)) * scale
				for sx := 0; sx < ss; sx++ {
					lx := (float64(px) + (float64(sx)+0.5)/float64(ss)) * scale

					// Outer squircle determines overall silhouette.
					if sdRoundedBox(lx, ly, iconShapes[0]) > 0 {
						continue
					}
					c := iconShapes[0].col
					for _, inner := range iconShapes[1:] {
						if sdRoundedBox(lx, ly, inner) <= 0 {
							c = inner.col
							break
						}
					}
					a := float64(c.A) / 255.0
					accR += float64(c.R) * a
					accG += float64(c.G) * a
					accB += float64(c.B) * a
					accA += a
				}
			}
			aAvg := accA * invSamples
			if aAvg <= 0 {
				continue
			}
			r := clampByte(accR * invSamples / aAvg)
			g := clampByte(accG * invSamples / aAvg)
			b := clampByte(accB * invSamples / aAvg)
			a := clampByte(aAvg * 255.0)
			dst.SetNRGBA(px, py, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst
}

func clampByte(v float64) uint8 {
	n := math.Round(v)
	if n <= 0 {
		return 0
	}
	if n >= 255 {
		return 255
	}
	return uint8(n)
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeIconDIB encodes a square NRGBA image as a Win32 32-bit BGRA DIB + 1bpp AND mask
// suitable for RT_ICON entries smaller than 256x256.
func encodeIconDIB(img *image.NRGBA) []byte {
	s := img.Bounds().Dx()
	xorBytes := s * s * 4
	maskStride := ((s + 31) / 32) * 4
	maskBytes := maskStride * s

	var out bytes.Buffer
	out.Grow(40 + xorBytes + maskBytes)

	le := binary.LittleEndian
	// BITMAPINFOHEADER (40 bytes)
	_ = binary.Write(&out, le, struct {
		Size          uint32
		Width         int32
		Height        int32
		Planes        uint16
		BitCount      uint16
		Compression   uint32
		SizeImage     uint32
		XPelsPerMeter int32
		YPelsPerMeter int32
		ClrUsed       uint32
		ClrImportant  uint32
	}{
		Size:        40,
		Width:       int32(s),
		Height:      int32(s * 2), // XOR + AND mask height
		Planes:      1,
		BitCount:    32,
		Compression: 0, // BI_RGB
		SizeImage:   uint32(xorBytes),
	})

	// XOR image data: bottom-up BGRA
	for y := s - 1; y >= 0; y-- {
		for x := 0; x < s; x++ {
			c := img.NRGBAAt(x, y)
			out.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}

	// AND mask: bottom-up 1bpp, bit=1 where pixel is fully transparent
	rowMask := make([]byte, maskStride)
	for y := s - 1; y >= 0; y-- {
		clear(rowMask)
		for x := 0; x < s; x++ {
			if img.NRGBAAt(x, y).A == 0 {
				rowMask[x/8] |= 0x80 >> (x & 7)
			}
		}
		out.Write(rowMask)
	}

	return out.Bytes()
}

func windowsManifest() string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="ChromeWindowTilerHub" version="%d.%d.%d.%d" processorArchitecture="*"/>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
      <activeCodePage xmlns="http://schemas.microsoft.com/SMI/2019/WindowsSettings">UTF-8</activeCodePage>
    </windowsSettings>
  </application>
</assembly>
`, appVersionNums[0], appVersionNums[1], appVersionNums[2], appVersionNums[3])
}

type verNode struct {
	key      string
	text     bool
	value    []byte
	valueLen int
	children []verNode
}

func (n verNode) encode() []byte {
	b := make([]byte, 6)
	for _, u := range utf16.Encode([]rune(n.key + "\x00")) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	pad := func() {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	pad()
	b = append(b, n.value...)
	for _, child := range n.children {
		pad()
		b = append(b, child.encode()...)
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], uint16(n.valueLen))
	if n.text {
		binary.LittleEndian.PutUint16(b[4:], 1)
	}
	return b
}

func versionInfo() []byte {
	le := binary.LittleEndian
	fixed := make([]byte, 52)
	le.PutUint32(fixed[0:], 0xFEEF04BD)
	le.PutUint32(fixed[4:], 0x00010000)
	le.PutUint32(fixed[8:], uint32(appVersionNums[0])<<16|uint32(appVersionNums[1]))
	le.PutUint32(fixed[12:], uint32(appVersionNums[2])<<16|uint32(appVersionNums[3]))
	copy(fixed[16:24], fixed[8:16])
	le.PutUint32(fixed[24:], 0x3F)
	le.PutUint32(fixed[32:], 0x00040004) // VOS_NT_WINDOWS32
	le.PutUint32(fixed[36:], 1)          // VFT_APP

	var table []verNode
	for _, s := range [][2]string{
		{"FileDescription", "Chrome Window Tiler Hub"},
		{"FileVersion", appVersionStr},
		{"InternalName", "tiler-hub.exe"},
		{"OriginalFilename", "tiler-hub.exe"},
		{"ProductName", "多 Profile 排版总控台"},
		{"ProductVersion", appVersionStr},
	} {
		text := utf16.Encode([]rune(s[1] + "\x00"))
		val := make([]byte, 2*len(text))
		for i, u := range text {
			le.PutUint16(val[2*i:], u)
		}
		table = append(table, verNode{key: s[0], text: true, value: val, valueLen: len(text)})
	}

	root := verNode{
		key:      "VS_VERSION_INFO",
		value:    fixed,
		valueLen: len(fixed),
		children: []verNode{
			{
				key:      "StringFileInfo",
				text:     true,
				children: []verNode{{key: "040904b0", text: true, children: table}},
			},
			{
				key:  "VarFileInfo",
				text: true,
				children: []verNode{
					{key: "Translation", value: []byte{0x09, 0x04, 0xB0, 0x04}, valueLen: 4},
				},
			},
		},
	}
	return root.encode()
}

func buildWinresSyso(goarch string, iconEntries []struct {
	size int
	data []byte
}) ([]byte, error) {
	arch, ok := map[string]struct{ machine, relocation uint16 }{
		"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
		"arm64": {0xAA64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
		"386":   {0x014C, 0x0007}, // IMAGE_REL_I386_DIR32NB
	}[goarch]
	if !ok {
		return nil, fmt.Errorf("unsupported Windows arch %q", goarch)
	}

	const (
		rtIcon      = 3
		rtGroupIcon = 14
		rtVersion   = 16
		rtManifest  = 24
		langENUS    = 0x0409
	)

	res := map[uint16]map[uint16][]byte{
		rtIcon:     {},
		rtVersion:  {1: versionInfo()},
		rtManifest: {1: []byte(windowsManifest())},
	}

	var group bytes.Buffer
	_ = binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(iconEntries))})
	for i, item := range iconEntries {
		id := uint16(i + 1)
		res[rtIcon][id] = item.data
		dim := byte(item.size)
		if item.size >= 256 {
			dim = 0
		}
		group.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&group, binary.LittleEndian, [2]uint16{1, 32})
		_ = binary.Write(&group, binary.LittleEndian, uint32(len(item.data)))
		_ = binary.Write(&group, binary.LittleEndian, id)
	}
	res[rtGroupIcon] = map[uint16][]byte{1: group.Bytes()}

	types := make([]uint16, 0, len(res))
	for t := range res {
		types = append(types, t)
	}
	slices.Sort(types)

	dirSize := func(n int) int { return 16 + 8*n }
	size := dirSize(len(types))
	count := 0
	for _, t := range types {
		size += dirSize(len(res[t])) + len(res[t])*dirSize(1)
		count += len(res[t])
	}
	entriesAt := size
	dataAt := entriesAt + 16*count

	raw := make([]byte, dataAt)
	le := binary.LittleEndian
	dir := func(at, n int) {
		le.PutUint16(raw[at+14:], uint16(n))
	}

	var relocs []uint32
	var data bytes.Buffer
	dir(0, len(types))
	next := dirSize(len(types))
	entry := entriesAt

	for i, t := range types {
		le.PutUint32(raw[16+8*i:], uint32(t))
		le.PutUint32(raw[16+8*i+4:], uint32(next)|0x80000000)

		ids := make([]uint16, 0, len(res[t]))
		for id := range res[t] {
			ids = append(ids, id)
		}
		slices.Sort(ids)

		idDir := next
		dir(idDir, len(ids))
		next += dirSize(len(ids))
		for j, id := range ids {
			le.PutUint32(raw[idDir+16+8*j:], uint32(id))
			le.PutUint32(raw[idDir+16+8*j+4:], uint32(next)|0x80000000)

			dir(next, 1)
			le.PutUint32(raw[next+16:], uint32(langENUS))
			le.PutUint32(raw[next+20:], uint32(entry))
			next += dirSize(1)

			for data.Len()%8 != 0 {
				data.WriteByte(0)
			}
			le.PutUint32(raw[entry:], uint32(dataAt+data.Len()))
			le.PutUint32(raw[entry+4:], uint32(len(res[t][id])))
			relocs = append(relocs, uint32(entry))
			entry += 16
			data.Write(res[t][id])
		}
	}

	raw = append(raw, data.Bytes()...)
	for len(raw)%4 != 0 {
		raw = append(raw, 0)
	}

	var out bytes.Buffer
	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(raw)
	symbolsAt := relocAt + 10*len(relocs)

	_ = binary.Write(&out, le, struct {
		Machine, Sections                   uint16
		Time, Symbols, SymbolCount          uint32
		OptionalHeaderSize, Characteristics uint16
	}{arch.machine, 1, 0, uint32(symbolsAt), 1, 0, 0})

	_ = binary.Write(&out, le, struct {
		Name                                        [8]byte
		VirtualSize, VirtualAddress, RawSize, RawAt uint32
		RelocAt, LineNumbersAt                      uint32
		Relocs, LineNumbers                         uint16
		Characteristics                             uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(raw)), uint32(rawAt), uint32(relocAt), 0, uint16(len(relocs)), 0, 0x40000040})

	out.Write(raw)
	for _, r := range relocs {
		_ = binary.Write(&out, le, r)
		_ = binary.Write(&out, le, uint32(0))
		_ = binary.Write(&out, le, arch.relocation)
	}
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, le, uint32(0))
	_ = binary.Write(&out, le, uint16(1))
	_ = binary.Write(&out, le, uint16(0))
	out.Write([]byte{3, 0})
	_ = binary.Write(&out, le, uint32(4))

	return out.Bytes(), nil
}

func writeFileMkdir(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func main() {
	if _, err := os.Stat("go.mod"); err != nil {
		log.Fatalf("please run genicons from hub/ directory: %v", err)
	}

	extSizes := []int{16, 48, 128}
	for _, s := range extSizes {
		pngBytes, err := encodePNG(renderIconImage(s))
		if err != nil {
			log.Fatalf("encode extension icon %d: %v", s, err)
		}
		outPath := filepath.Join("..", "extension", "icons", fmt.Sprintf("icon%d.png", s))
		if err := writeFileMkdir(outPath, pngBytes); err != nil {
			log.Fatalf("write %s: %v", outPath, err)
		}
	}

	winSizes := []int{16, 24, 32, 48, 64, 128, 256}
	iconEntries := make([]struct {
		size int
		data []byte
	}, 0, len(winSizes))

	var appIcon256 []byte
	for _, s := range winSizes {
		img := renderIconImage(s)
		if s == 256 {
			pngBytes, err := encodePNG(img)
			if err != nil {
				log.Fatalf("encode 256 png: %v", err)
			}
			appIcon256 = pngBytes
			iconEntries = append(iconEntries, struct {
				size int
				data []byte
			}{size: s, data: pngBytes})
		} else {
			iconEntries = append(iconEntries, struct {
				size int
				data []byte
			}{size: s, data: encodeIconDIB(img)})
		}
	}

	if err := writeFileMkdir(filepath.Join("assets", "app-icon.png"), appIcon256); err != nil {
		log.Fatalf("write assets/app-icon.png: %v", err)
	}

	for _, arch := range []string{"amd64", "arm64"} {
		sysoBytes, err := buildWinresSyso(arch, iconEntries)
		if err != nil {
			log.Fatalf("build syso (%s): %v", arch, err)
		}
		outPath := fmt.Sprintf("rsrc_windows_%s.syso", arch)
		if err := os.WriteFile(outPath, sysoBytes, 0o644); err != nil {
			log.Fatalf("write %s: %v", outPath, err)
		}
	}

	fmt.Println("Generated extension/icons/icon{16,48,128}.png, hub/assets/app-icon.png, and rsrc_windows_{amd64,arm64}.syso")
}
