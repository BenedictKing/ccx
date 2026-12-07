package utils

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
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
