package main

import (
	"bufio"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
)

const scanPNGSignature = "\x89PNG\r\n\x1a\n"

type scanPNGDataChunk struct {
	offset int64
	length int64
}

type scanPNG struct {
	header    [13]byte
	height    int64
	rowBytes  int64
	data      []scanPNGDataChunk
	dataStart int64
	dataEnd   int64
}

// scanimage can finish the PNG container even when M1136's HPAIO stream ends
// a few rows early (issue #136). Keep complete rows, including their original
// filters, and correct the height. Preserve the DPI and other metadata.
func repairM1136ScanPNG(ctx context.Context, path string, dpi int) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	scan, err := readScanPNG(ctx, file, info.Size())
	if err != nil {
		return 0, err
	}
	compressed := scan.compressedData(file)
	pixels, err := zlib.NewReader(compressed)
	if err != nil {
		return 0, err
	}
	rows, rowErr := scan.countRows(ctx, bufio.NewReader(pixels))
	pixels.Close()
	if errors.Is(rowErr, io.EOF) {
		if _, err := compressed.ReadByte(); !errors.Is(err, io.EOF) {
			return 0, errors.New("PNG 像素流结尾无效")
		}
		if rows == scan.height {
			return 0, nil
		}
	} else if !errors.Is(rowErr, io.ErrUnexpectedEOF) {
		return 0, rowErr
	}

	// Limit recovery to at most 1 mm of missing rows at the requested DPI.
	missing := scan.height - rows
	if rows == 0 || missing == 0 || missing*254 > int64(dpi)*10 {
		return 0, fmt.Errorf("收到 %d / %d 个完整像素行: %w", rows, scan.height, rowErr)
	}
	if err := scan.rewrite(ctx, file, info, rows); err != nil {
		return 0, err
	}
	return missing, nil
}

func readScanPNG(ctx context.Context, file *os.File, size int64) (scanPNG, error) {
	var scan scanPNG
	var signature [len(scanPNGSignature)]byte
	if _, err := file.ReadAt(signature[:], 0); err != nil || string(signature[:]) != scanPNGSignature {
		return scan, errors.New("PNG 签名无效")
	}
	var prefix [8]byte
	var checksum [4]byte
	buffer := make([]byte, 32*1024)
	for offset := int64(len(signature)); ; {
		if err := ctx.Err(); err != nil {
			return scan, err
		}
		if _, err := file.ReadAt(prefix[:], offset); err != nil {
			return scan, err
		}
		length := int64(binary.BigEndian.Uint32(prefix[:4]))
		end := offset + int64(len(prefix)+len(checksum)) + length
		kind := string(prefix[4:])
		if length > math.MaxInt32 || end > size {
			return scan, fmt.Errorf("PNG %s 块长度无效", kind)
		}
		crc := crc32.NewIEEE()
		if _, err := io.CopyBuffer(crc, io.NewSectionReader(file, offset+4, length+4), buffer); err != nil {
			return scan, err
		}
		if _, err := file.ReadAt(checksum[:], end-4); err != nil {
			return scan, err
		}
		if crc.Sum32() != binary.BigEndian.Uint32(checksum[:]) {
			return scan, fmt.Errorf("PNG %s 块校验失败", kind)
		}
		if offset == int64(len(signature)) && kind != "IHDR" {
			return scan, errors.New("PNG 缺少 IHDR 块")
		}
		switch kind {
		case "IHDR":
			if offset != int64(len(signature)) || length != int64(len(scan.header)) {
				return scan, errors.New("PNG IHDR 块无效")
			}
			if _, err := file.ReadAt(scan.header[:], offset+8); err != nil {
				return scan, err
			}
			if err := scan.readHeader(); err != nil {
				return scan, err
			}
		case "IDAT":
			if scan.dataStart == 0 {
				scan.dataStart = offset
			} else if scan.dataEnd != offset {
				return scan, errors.New("PNG IDAT 块不连续")
			}
			scan.data = append(scan.data, scanPNGDataChunk{offset + 8, length})
			scan.dataEnd = end
		case "IEND":
			if length != 0 || scan.dataStart == 0 || end != size {
				return scan, errors.New("PNG IEND 块无效")
			}
			return scan, nil
		default:
			if prefix[4]&0x20 == 0 {
				return scan, fmt.Errorf("扫描 PNG 包含不支持的关键块 %s", kind)
			}
		}
		offset = end
	}
}

func (scan *scanPNG) readHeader() error {
	width := int64(binary.BigEndian.Uint32(scan.header[:4]))
	scan.height = int64(binary.BigEndian.Uint32(scan.header[4:8]))
	depth, color := scan.header[8], scan.header[9]
	if width == 0 || width > math.MaxInt32 || scan.height == 0 || scan.height > math.MaxInt32 ||
		scan.header[10] != 0 || scan.header[11] != 0 || scan.header[12] != 0 {
		return errors.New("扫描 PNG 的尺寸或编码无效")
	}
	// scanimage writes non-interlaced RGB or grayscale (including 1-bit lineart).
	switch {
	case color == 0 && (depth == 1 || depth == 8 || depth == 16):
		scan.rowBytes = 1 + (width*int64(depth)+7)/8
	case color == 2 && (depth == 8 || depth == 16):
		scan.rowBytes = 1 + width*3*int64(depth)/8
	default:
		return errors.New("扫描 PNG 的颜色格式无效")
	}
	if scan.rowBytes > math.MaxInt64/scan.height {
		return errors.New("扫描 PNG 的像素数据过大")
	}
	return nil
}

func (scan *scanPNG) compressedData(file *os.File) *bufio.Reader {
	parts := make([]io.Reader, 0, len(scan.data))
	for _, chunk := range scan.data {
		parts = append(parts, io.NewSectionReader(file, chunk.offset, chunk.length))
	}
	return bufio.NewReader(io.MultiReader(parts...))
}

func (scan *scanPNG) countRows(ctx context.Context, pixels *bufio.Reader) (int64, error) {
	for row := int64(0); ; row++ {
		if err := ctx.Err(); err != nil {
			return row, err
		}
		filter, err := pixels.ReadByte()
		if err != nil {
			return row, err
		}
		if row == scan.height || filter > 4 {
			return row, errors.New("PNG 像素行或滤镜无效")
		}
		if _, err := io.CopyN(io.Discard, pixels, scan.rowBytes-1); err != nil {
			return row, err
		}
	}
}

func (scan *scanPNG) rewrite(ctx context.Context, from *os.File, info os.FileInfo, rows int64) error {
	out, err := os.CreateTemp(filepath.Dir(from.Name()), ".scan-recovery-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()

	if _, err := io.WriteString(out, scanPNGSignature); err != nil {
		return err
	}
	header := scan.header
	binary.BigEndian.PutUint32(header[4:8], uint32(rows))
	if err := writeScanPNGChunk(out, "IHDR", header[:]); err != nil {
		return err
	}
	const afterIHDR = int64(len(scanPNGSignature) + 12 + 13)
	if _, err := io.Copy(out, io.NewSectionReader(from, afterIHDR, scan.dataStart-afterIHDR)); err != nil {
		return err
	}
	if err := scan.writePixels(out, from, rows); err != nil {
		return err
	}
	if _, err := io.Copy(out, io.NewSectionReader(from, scan.dataEnd, info.Size()-scan.dataEnd)); err != nil {
		return err
	}
	if err := out.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := from.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(out.Name(), from.Name())
}

func (scan *scanPNG) writePixels(to, from *os.File, rows int64) error {
	pixels, err := zlib.NewReader(scan.compressedData(from))
	if err != nil {
		return err
	}
	defer pixels.Close()
	chunks := bufio.NewWriterSize(scanPNGIDATWriter{to}, 64*1024)
	encoder, err := zlib.NewWriterLevel(chunks, zlib.BestSpeed)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(encoder, pixels, rows*scan.rowBytes)
	if err := errors.Join(copyErr, encoder.Close()); err != nil {
		return err
	}
	return chunks.Flush()
}

type scanPNGIDATWriter struct{ output io.Writer }

func (writer scanPNGIDATWriter) Write(data []byte) (int, error) {
	if err := writeScanPNGChunk(writer.output, "IDAT", data); err != nil {
		return 0, err
	}
	return len(data), nil
}

func writeScanPNGChunk(w io.Writer, kind string, data []byte) error {
	var prefix [8]byte
	binary.BigEndian.PutUint32(prefix[:4], uint32(len(data)))
	copy(prefix[4:], kind)
	if _, err := w.Write(prefix[:]); err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.Update(crc32.ChecksumIEEE(prefix[4:]), crc32.IEEETable, data))
	_, err := w.Write(checksum[:])
	return err
}
