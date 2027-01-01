package utils

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func compressForLimitTest(t *testing.T, encoding string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	switch encoding {
	case "gzip":
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(payload); err != nil {
			t.Fatalf("gzip write: %v", err)
		}
		if err := w.Close(); err != nil {
			t.Fatalf("gzip close: %v", err)
		}
	case "deflate":
		w := zlib.NewWriter(&buf)
		if _, err := w.Write(payload); err != nil {
			t.Fatalf("zlib write: %v", err)
		}
		if err := w.Close(); err != nil {
			t.Fatalf("zlib close: %v", err)
		}
	case "zstd":
		w, err := zstd.NewWriter(&buf)
		if err != nil {
			t.Fatalf("zstd.NewWriter: %v", err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatalf("zstd write: %v", err)
		}
		if err := w.Close(); err != nil {
			t.Fatalf("zstd close: %v", err)
		}
	default:
		t.Fatalf("unknown encoding %q", encoding)
	}
	return buf.Bytes()
}

// 请求体解压必须受限：超过 limit 返回 ErrDecompressionLimitExceeded，而不是无上限读入内存。
func TestDecompressBytesByEncodingWithLimit(t *testing.T) {
	// 高压缩比载荷：64 MiB 解压后体积，压缩后仅数十 KiB。
	bomb := bytes.Repeat([]byte("a"), 64*1024*1024)
	small := []byte(`{"model":"gpt-5","stream":true}`)

	for _, encoding := range []string{"gzip", "deflate", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			t.Run("超过上限返回超限错误", func(t *testing.T) {
				compressed := compressForLimitTest(t, encoding, bomb)
				if len(compressed) >= 1024*1024 {
					t.Fatalf("压缩体应远小于解压体, got %d bytes", len(compressed))
				}
				got, err := DecompressBytesByEncodingWithLimit(compressed, encoding, 1024*1024)
				if !errors.Is(err, ErrDecompressionLimitExceeded) {
					t.Fatalf("err = %v, want ErrDecompressionLimitExceeded", err)
				}
				if got != nil {
					t.Fatalf("超限时不应返回解压结果, got %d bytes", len(got))
				}
			})
			t.Run("恰好等于上限时正常返回", func(t *testing.T) {
				compressed := compressForLimitTest(t, encoding, small)
				got, err := DecompressBytesByEncodingWithLimit(compressed, encoding, int64(len(small)))
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				if !bytes.Equal(got, small) {
					t.Fatalf("decompressed = %q, want %q", got, small)
				}
			})
			t.Run("超出一字节即判定超限", func(t *testing.T) {
				compressed := compressForLimitTest(t, encoding, small)
				_, err := DecompressBytesByEncodingWithLimit(compressed, encoding, int64(len(small))-1)
				if !errors.Is(err, ErrDecompressionLimitExceeded) {
					t.Fatalf("err = %v, want ErrDecompressionLimitExceeded", err)
				}
			})
			t.Run("limit 非正数时不限制", func(t *testing.T) {
				compressed := compressForLimitTest(t, encoding, small)
				got, err := DecompressBytesByEncodingWithLimit(compressed, encoding, 0)
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				if !bytes.Equal(got, small) {
					t.Fatalf("decompressed = %q, want %q", got, small)
				}
			})
			t.Run("上游响应解压保持无上限行为", func(t *testing.T) {
				compressed := compressForLimitTest(t, encoding, small)
				got, err := DecompressBytesByEncoding(compressed, encoding)
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				if !bytes.Equal(got, small) {
					t.Fatalf("decompressed = %q, want %q", got, small)
				}
			})
		})
	}
}

func TestDecompressBytesByEncodingWithLimit_UnsupportedEncodingKeepsBody(t *testing.T) {
	body := []byte("raw")
	got, err := DecompressBytesByEncodingWithLimit(body, "br", 1024)
	if err == nil || !strings.Contains(err.Error(), "unsupported content-encoding") {
		t.Fatalf("err = %v, want unsupported content-encoding", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("不支持的编码应原样返回请求体, got %q", got)
	}
}

func TestDecompressBytesByEncodingWithLimit_IdentityPassthrough(t *testing.T) {
	body := []byte(`{"model":"gpt-5"}`)
	got, err := DecompressBytesByEncodingWithLimit(body, "identity", int64(len(body)))
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("decompressed = %q, want %q", got, body)
	}
}

// zstdEmptyFrame 构造内容为空的最小 zstd 帧，header 为 magic 之后的帧头（描述符 + 窗口描述符或内容长度）。
func zstdEmptyFrame(header ...byte) []byte {
	frame := append([]byte{0x28, 0xb5, 0x2f, 0xfd}, header...)
	return append(frame, 0x01, 0x00, 0x00) // 末块、raw 类型、长度 0
}

// zstd 解码器按帧头声明的窗口预分配内存：超过 8 MiB 必须在分配前拒绝，否则 9 字节输入即可占用 512 MiB。
func TestZstdDecodeRejectsOversizedWindowBeforeAllocation(t *testing.T) {
	const maxAlloc = 32 << 20
	tests := []struct {
		name    string
		frame   []byte
		wantErr error
	}{
		{name: "窗口恰好 8 MiB 时放行", frame: zstdEmptyFrame(0x00, 0x68)},
		{name: "窗口 9 MiB 时拒绝", frame: zstdEmptyFrame(0x00, 0x69), wantErr: zstd.ErrWindowSizeExceeded},
		{name: "窗口 512 MiB 时拒绝", frame: zstdEmptyFrame(0x00, 0x98), wantErr: zstd.ErrWindowSizeExceeded},
		{name: "单段帧内容长度 512 MiB 时拒绝", frame: zstdEmptyFrame(0xa0, 0x00, 0x00, 0x00, 0x20), wantErr: zstd.ErrDecoderSizeExceeded},
	}
	decoders := []struct {
		name   string
		decode func([]byte) error
	}{
		{name: "请求体", decode: func(frame []byte) error {
			_, err := DecompressBytesByEncodingWithLimit(frame, "zstd", 1024*1024)
			return err
		}},
		{name: "上游响应流", decode: func(frame []byte) error {
			resp := &http.Response{
				Header: http.Header{"Content-Encoding": {"zstd"}},
				Body:   io.NopCloser(bytes.NewReader(frame)),
			}
			if err := DecompressResponseBodyIfNeeded(resp); err != nil {
				return err
			}
			defer resp.Body.Close()
			_, err := io.Copy(io.Discard, resp.Body)
			return err
		}},
	}

	for _, decoder := range decoders {
		for _, tt := range tests {
			t.Run(decoder.name+"/"+tt.name, func(t *testing.T) {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				err := decoder.decode(tt.frame)
				runtime.ReadMemStats(&after)

				if !errors.Is(err, tt.wantErr) {
					t.Errorf("err = %v, want %v", err, tt.wantErr)
				}
				if allocated := after.TotalAlloc - before.TotalAlloc; allocated > maxAlloc {
					t.Errorf("解码 %d 字节输入分配了 %d MiB，上限 %d MiB", len(tt.frame), allocated>>20, maxAlloc>>20)
				}
			})
		}
	}
}

// 窗口上限约束的是回溯距离而非内容大小：大于 8 MiB 的正常内容仍须完整解压。
func TestZstdDecodeAllowsContentLargerThanWindow(t *testing.T) {
	payload := make([]byte, 20<<20)
	rand.New(rand.NewSource(1)).Read(payload[:10<<20])
	copy(payload[10<<20:], payload[4<<20:14<<20])

	var compressed bytes.Buffer
	w, err := zstd.NewWriter(&compressed, zstd.WithWindowSize(8<<20))
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatalf("zstd write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zstd close: %v", err)
	}

	got, err := DecompressBytesByEncodingWithLimit(compressed.Bytes(), "zstd", int64(len(payload)))
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("解压结果与原文不一致, got %d bytes, want %d", len(got), len(payload))
	}
}
