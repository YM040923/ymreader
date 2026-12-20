package archive

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// 让测试二进制充当 cwebp 子进程，核对实际参数并原样回传 stdin，无需 shell。
func TestMain(m *testing.M) {
	if encoded := os.Getenv("GO_ARCHIVE_TEST_FFMPEG_OUTPUT"); encoded != "" {
		out, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			os.Exit(1)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		_, _ = os.Stdout.Write(out)
		return
	}
	if want := os.Getenv("GO_ARCHIVE_TEST_CWEBP_ARGS"); want != "" {
		if !reflect.DeepEqual(os.Args[1:], strings.Fields(want)) {
			fmt.Fprintf(os.Stderr, "args = %q, want %q", os.Args[1:], want)
			os.Exit(1)
		}
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func TestBuildCwebpCropArgs(t *testing.T) {
	for _, tt := range []struct {
		name                   string
		srcW, srcH, dstW, dstH int
		want                   []string
	}{
		{"same ratio", 800, 1120, 400, 560, nil},
		{"tall strip", 720, 9074, 400, 560, []string{"-crop", "0", "0", "720", "1008"}},
		{"wide spread", 1600, 1200, 400, 560, []string{"-crop", "372", "0", "856", "1200"}},
		{"odd center offset", 1603, 1200, 400, 560, []string{"-crop", "372", "0", "856", "1200"}},
		{"odd height rounded down", 721, 2000, 400, 560, []string{"-crop", "0", "0", "721", "1008"}},
		{"single column", 1, 10, 400, 560, []string{"-crop", "0", "0", "1", "1"}},
		{"single row", 10, 1, 400, 560, []string{"-crop", "4", "0", "1", "1"}},
		{"single pixel", 1, 1, 400, 560, nil},
		{"zero source width", 0, 560, 400, 560, nil},
		{"invalid target height", 400, 560, 400, -1, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := buildCwebpCropArgs(tt.srcW, tt.srcH, tt.dstW, tt.dstH)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("crop args = %v, want %v", got, tt.want)
			}
		})
	}
}

// 两张图中只有目标比例的取景区域为红色，其他区域为绿色。
func cwebpCropSources(t *testing.T) (tallJPEG, wideWebP []byte) {
	t.Helper()
	strip := image.NewRGBA(image.Rect(0, 0, 80, 400))
	for y := 0; y < 400; y++ {
		c := color.RGBA{G: 255, A: 255}
		if y < 112 {
			c = color.RGBA{R: 255, A: 255}
		}
		for x := 0; x < 80; x++ {
			strip.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, strip, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}

	// 160x56 无损 WebP，中心 40x56 为红色。测试不依赖外部工具生成源图。
	wideWebP, err := base64.StdEncoding.DecodeString("UklGRkgAAABXRUJQVlA4TDwAAAAvn8ANAB8gICEyyGw73RDTEPoH8WpoAgGCBv+t5j/GPEMGCiLZoN4nI830Uc68Biai/xOAcLvOMcK3BAA=")
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), wideWebP
}

func TestResizeWithCwebpStreamsOriginalImage(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tall, wide := cwebpCropSources(t)
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 40, 56))); err != nil {
		t.Fatal(err)
	}
	// 只留 PNG 签名和 IHDR，确保同宽高比时不裁剪，也不尝试解码像素。
	for _, tt := range []struct {
		name   string
		source []byte
		crop   string
	}{
		{"tall JPEG", tall, "-crop 0 0 80 112 "},
		{"wide WebP", wide, "-crop 60 0 40 56 "},
		{"same ratio PNG header", pngBuf.Bytes()[:33], ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GO_ARCHIVE_TEST_CWEBP_ARGS", "-quiet -mt -low_memory "+tt.crop+"-resize 20 28 -q 80 -o - -- -")
			out, err := resizeWithCwebp(exe, tt.source, 20, 28, 80)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out, tt.source) {
				t.Fatal("cwebp did not receive the original compressed bytes")
			}
		})
	}
}

func TestResizeWithCwebpRejectsUnknownHeader(t *testing.T) {
	_, err := resizeWithCwebp("cwebp", []byte("not an image"), 400, 560, 80)
	if !errors.Is(err, image.ErrFormat) {
		t.Fatalf("expected a header error before invoking cwebp, got %v", err)
	}
}

// 模拟非回寻管道：首帧为 160x56 的 VP8L，第二帧是带 ALPH 的局部 VP8。
func zeroLengthAnimatedWebP(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	out.WriteString("RIFF\x00\x00\x00\x00WEBP")
	chunk := func(tag string, data []byte) {
		var size [4]byte
		binary.LittleEndian.PutUint32(size[:], uint32(len(data)))
		out.WriteString(tag)
		out.Write(size[:])
		out.Write(data)
	}
	chunk("VP8X", []byte{0x12, 0, 0, 0, 159, 0, 0, 55, 0, 0})
	chunk("ANIM", []byte{0, 0, 0, 0, 3, 0})
	_, wide := cwebpCropSources(t)
	chunk("ANMF", append([]byte{0, 0, 0, 0, 0, 0, 159, 0, 0, 55, 0, 0, 80, 0, 0, 2}, wide[12:]...))
	pixel, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	frame := []byte{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 120, 0, 0, 1}
	frame = append(frame, "ALPH\x02\x00\x00\x00\x00\x80"...)
	chunk("ANMF", append(frame, pixel[12:]...))
	return out.Bytes()
}

func twoFrameGIF(t *testing.T) []byte {
	t.Helper()
	palette := color.Palette{color.Transparent, color.White}
	a := image.NewPaletted(image.Rect(0, 0, 8, 8), palette)
	b := image.NewPaletted(a.Bounds(), palette)
	a.SetColorIndex(1, 1, 1)
	b.SetColorIndex(6, 6, 1)
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{a, b}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestResizeWithFfmpegGIF(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, raw := twoFrameGIF(t), zeroLengthAnimatedWebP(t)
	if gifFrameCount(src) != 2 {
		t.Fatal("incorrect GIF frame count")
	}
	t.Setenv("GO_ARCHIVE_TEST_FFMPEG_OUTPUT", base64.StdEncoding.EncodeToString(raw))
	got, err := resizeWithFfmpeg(exe, src, 160, 56, 80)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(raw)
	binary.LittleEndian.PutUint32(want[4:], uint32(len(want)-8))
	if !bytes.Equal(got, want) {
		t.Fatal("only the RIFF length should change")
	}
	if !bytes.Equal(finishGIFWebP(got, 160, 56, 2), want) {
		t.Fatal("valid animation changed")
	}
	trailer := append(bytes.Clone(raw), want[4:8]...)
	t.Setenv("GO_ARCHIVE_TEST_FFMPEG_OUTPUT", base64.StdEncoding.EncodeToString(trailer))
	if got, err := resizeWithFfmpeg(exe, src, 160, 56, 80); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("misplaced RIFF length: %v", err)
	}
	trailer[len(trailer)-1] ^= 1
	if finishGIFWebP(trailer, 160, 56, 2) != nil || finishGIFWebP(append(bytes.Clone(want), want[4:8]...), 160, 56, 2) != nil {
		t.Fatal("accepted unrelated trailer")
	}
	_, static := cwebpCropSources(t)
	t.Setenv("GO_ARCHIVE_TEST_FFMPEG_OUTPUT", base64.StdEncoding.EncodeToString(static))
	if _, err := resizeWithFfmpeg(exe, src, 160, 56, 80); err == nil {
		t.Fatal("accepted the first frame as the animation")
	}
	if got, err := resizeWithFfmpeg(exe, static, 160, 56, 80); err != nil || !bytes.Equal(got, static) {
		t.Fatalf("static WebP changed: %v", err)
	}
}

func TestResizeWithFfmpegTransparentGIF(t *testing.T) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in PATH")
	}
	out, err := resizeWithFfmpeg(path, twoFrameGIF(t), 32, 32, 80)
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(out[4:]) != uint32(len(out)-8) || !bytes.Contains(out, []byte("ALPH")) {
		t.Fatal("missing RIFF size or transparency")
	}
}

func TestGIFWebPRejectsIncomplete(t *testing.T) {
	raw := zeroLengthAnimatedWebP(t)
	for n := 0; n < len(raw); n++ {
		if finishGIFWebP(raw[:n], 160, 56, 2) != nil {
			t.Fatalf("accepted %d/%d bytes", n, len(raw))
		}
	}
	last := bytes.LastIndex(raw, []byte("ANMF"))
	vp8 := bytes.LastIndex(raw, []byte("VP8 "))
	for name, offset := range map[string]int{
		"signature": 0, "nonzero length": 4, "form": 8, "VP8X length": 16,
		"canvas": 24, "ANIM": 30, "frame length": last + 7, "frame offset": last + 8,
		"frame dimensions": last + 14, "alpha length": last + 28, "alpha mode": last + 32,
		"inner size": vp8 + 4, "VP8 magic": vp8 + 11, "VP8 width": vp8 + 14,
	} {
		bad := bytes.Clone(raw)
		bad[offset] ^= 0xff
		before := bytes.Clone(bad)
		if finishGIFWebP(bad, 160, 56, 2) != nil || !bytes.Equal(bad, before) {
			t.Errorf("accepted or modified bad %s", name)
		}
	}
	// 伪造长度自洽、尺寸正确但只有帧头的末帧；DecodeConfig 无法发现这种损坏。
	fake := bytes.Clone(raw[:vp8+8+10])
	binary.LittleEndian.PutUint32(fake[vp8+4:], 10)
	binary.LittleEndian.PutUint32(fake[last+4:], uint32(len(fake)-last-8))
	if finishGIFWebP(fake, 160, 56, 2) != nil {
		t.Fatal("accepted an undecodable final frame")
	}
	if finishGIFWebP(raw, 160, 56, 3) != nil || finishGIFWebP(append(raw, 0, 0), 160, 56, 2) != nil {
		t.Fatal("accepted missing frame or trailing bytes")
	}
}

func TestResizeWithCwebpRealCrop(t *testing.T) {
	path, err := exec.LookPath("cwebp")
	if err != nil {
		t.Skip("cwebp not installed in PATH")
	}
	tall, wide := cwebpCropSources(t)
	for name, source := range map[string][]byte{"tall JPEG": tall, "wide WebP": wide} {
		t.Run(name, func(t *testing.T) {
			out, err := resizeWithCwebp(path, source, 20, 28, 90)
			if err != nil {
				t.Fatal(err)
			}
			img, format, err := image.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			if format != "webp" || img.Bounds() != image.Rect(0, 0, 20, 28) {
				t.Fatalf("got %s %v, want 20x28 WebP", format, img.Bounds())
			}
			for _, x := range []int{2, 17} {
				r, g, _, _ := img.At(x, 25).RGBA()
				if r>>8 < 160 || g>>8 > 80 {
					t.Errorf("pixel (%d,25): red=%d green=%d, want red crop", x, r>>8, g>>8)
				}
			}
		})
	}
}
