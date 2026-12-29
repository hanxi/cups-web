package main

import (
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// host 来自已发现的 M7650DNF 设备，不能直接使用请求中的设备名。
func runM7650Scan(ctx context.Context, logBuf *scanBuffer, host, mode string, dpi int, source, format, outputPath string) error {
	brMode := map[string]string{"Color": "color", "Gray": "gray", "Lineart": "bw"}[mode]
	resolution := strconv.Itoa(dpi)
	if brMode == "" || !slices.Contains(m7650Resolutions, resolution) || !supportedScanFormats[format] {
		return fmt.Errorf("M7650DNF 不支持该扫描模式、分辨率或格式")
	}
	args := []string{"--host", host, "-m", brMode, "-r", resolution}
	switch source {
	case "", "Flatbed":
		// 一体机会记住上一次选中的来源，必须显式切回平板。
		args = append(args, "--flatbed")
	case "ADF":
		if format != "pdf" {
			return fmt.Errorf("M7650DNF 送稿器扫描请选择 PDF")
		}
		args = append(args, "--adf")
	default:
		return fmt.Errorf("M7650DNF 不支持该扫描来源")
	}

	// brscan 按后缀选编码，并在 ADF 模式下写 .partN。隔离每次调用的文件，
	// 即使进程被取消也能清理所有临时页，重扫成功后再原子替换旧页。
	dir, err := os.MkdirTemp(filepath.Dir(outputPath), ".m7650-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// 直出 PDF 保留设备的压缩数据。图片只请求设备的原生格式，避免
	// brscan 在 Linux 上调用 macOS 专用的 sips 转码。
	native := "png"
	if format == "pdf" {
		native = "pdf"
	} else if mode == "Color" {
		native = "jpeg"
	}
	path := filepath.Join(dir, "scan."+native)
	cmd := exec.CommandContext(ctx, m7650Binary, append(args, "--", path)...)
	cmd.Stderr = logBuf
	// 先让 Python 执行 finally 释放设备，超时后再强制结束。
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("M7650DNF 扫描失败: %w", err)
	}
	if native != format {
		dst := filepath.Join(dir, "scan."+format)
		if err := convertM7650Image(ctx, path, dst, format); err != nil {
			return fmt.Errorf("M7650DNF 扫描图像转换失败: %w", err)
		}
		path = dst
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	return os.Rename(path, outputPath)
}

func convertM7650Image(ctx context.Context, src, dst, format string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	config, _, err := image.DecodeConfig(in)
	if err != nil {
		return err
	}
	// 1200 dpi 的 A4 约为 9921 × 14031，先限制网络设备返回的尺寸再解码。
	if config.Width <= 0 || config.Width > 10200 || config.Height <= 0 || config.Height > 14400 {
		return fmt.Errorf("扫描图像尺寸异常: %dx%d", config.Width, config.Height)
	}
	if _, err = in.Seek(0, 0); err != nil {
		return err
	}
	img, _, err := image.Decode(in)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if format == "png" {
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		err = encoder.Encode(out, img)
	} else {
		err = jpeg.Encode(out, img, &jpeg.Options{Quality: 95})
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}
