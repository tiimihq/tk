package theme

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
)

// imageKind says what an image's bytes are, by content and not by name.
func imageKind(b []byte) string {
	switch {
	case len(b) >= 8 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "jpeg"
	case len(b) >= 16 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

var mimeOf = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "webp": "image/webp"}

// checkImage validates an image file: that its content is the kind its name says, that its dimensions and
// pixel count are bounded, and (for PNG and JPEG, which Go can decode) that it decodes. A WebP is checked
// by its header only, because Go has no decoder for it: the web view's own decoder is the one that runs.
func checkImage(name string, b []byte) (kind string, w, h int, err error) {
	kind = imageKind(b)
	ext := strings.ToLower(name[strings.LastIndex(name, ".")+1:])
	if ext == "jpg" {
		ext = "jpeg"
	}
	if kind == "" || kind != ext {
		return "", 0, 0, fmt.Errorf("the content is not a %s image", ext)
	}
	switch kind {
	case "png", "jpeg":
		var cfg image.Config
		if kind == "png" {
			cfg, err = png.DecodeConfig(bytes.NewReader(b))
		} else {
			cfg, err = jpeg.DecodeConfig(bytes.NewReader(b))
		}
		if err != nil {
			return "", 0, 0, fmt.Errorf("the image header is not valid")
		}
		w, h = cfg.Width, cfg.Height
		if err = checkDims(w, h); err != nil {
			return "", 0, 0, err
		}
		// Dimensions are bounded, so decoding is bounded: decode fully to catch truncated or malformed data.
		if kind == "png" {
			_, err = png.Decode(bytes.NewReader(b))
		} else {
			_, err = jpeg.Decode(bytes.NewReader(b))
		}
		if err != nil {
			return "", 0, 0, fmt.Errorf("the image does not decode")
		}
	case "webp":
		w, h, err = webpSize(b)
		if err != nil {
			return "", 0, 0, err
		}
		if err = checkDims(w, h); err != nil {
			return "", 0, 0, err
		}
	}
	return kind, w, h, nil
}

func checkDims(w, h int) error {
	switch {
	case w < 1 || h < 1:
		return fmt.Errorf("the image has no size")
	case w > MaxImageDim || h > MaxImageDim:
		return fmt.Errorf("the image is %dx%d; the most allowed is %d on a side", w, h, MaxImageDim)
	case w*h > MaxImagePixels:
		return fmt.Errorf("the image has %d pixels; the most allowed is %d", w*h, MaxImagePixels)
	}
	return nil
}

// webpSize reads the canvas size from a WebP header (lossy, lossless or extended).
func webpSize(b []byte) (int, int, error) {
	bad := fmt.Errorf("the WebP header is not valid")
	if len(b) < 30 {
		return 0, 0, bad
	}
	if int(binary.LittleEndian.Uint32(b[4:8]))+8 != len(b) {
		return 0, 0, fmt.Errorf("the WebP length does not match the file")
	}
	switch string(b[12:16]) {
	case "VP8 ":
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, bad
		}
		return int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff), nil
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, bad
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, nil
	case "VP8X":
		w := int(b[24]) | int(b[25])<<8 | int(b[26])<<16
		h := int(b[27]) | int(b[28])<<8 | int(b[29])<<16
		return w + 1, h + 1, nil
	}
	return 0, 0, bad
}

// checkFont validates a WOFF2 file's header: its signature, that the declared length is the real length,
// that nothing but the font is inside (no metadata or private block), and that it does not claim to expand
// beyond a bound. Parsing and sanitizing the glyph data is the web view's job, and is not claimed here.
func checkFont(b []byte) error {
	if len(b) < 48 || string(b[:4]) != "wOF2" {
		return fmt.Errorf("the file is not a WOFF2 font")
	}
	if int(binary.BigEndian.Uint32(b[8:12])) != len(b) {
		return fmt.Errorf("the font's declared length does not match the file")
	}
	if n := binary.BigEndian.Uint16(b[12:14]); n < 1 || n > 128 {
		return fmt.Errorf("the font has an implausible table count")
	}
	if binary.BigEndian.Uint16(b[14:16]) != 0 {
		return fmt.Errorf("the font header is not valid")
	}
	if binary.BigEndian.Uint32(b[16:20]) > 8<<20 {
		return fmt.Errorf("the font expands to more than 8 MiB")
	}
	if binary.BigEndian.Uint32(b[28:32]) != 0 || binary.BigEndian.Uint32(b[40:44]) != 0 {
		return fmt.Errorf("the font carries a metadata or private block, which is not allowed")
	}
	return nil
}
