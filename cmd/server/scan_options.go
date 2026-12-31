package main

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// scanModeValueRegexp 是提交 scan mode 的字符底线:字母数字开头,后续可含
// 空格和常见符号,最长 64 字符。无论走设备上报值还是白名单回退都要先过它。
var scanModeValueRegexp = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._+-]{0,63}$`)

func validScanModeValue(mode string) bool {
	return scanModeValueRegexp.MatchString(mode)
}

// scanTuning 是提交给 scanimage 的亮度/对比度调节值。
// nil 表示未提交或提交值等于设备默认值,不向 scanimage 追加对应参数。
type scanTuning struct {
	Brightness *int
	Contrast   *int
}

// loadScanOptionsForValidation 在提交任务时取一次设备选项,用于校验 mode 与
// brightness / contrast。探测失败或超时 10s 返回 nil,调用方按任务书 3.1
// 退回现有 mode 白名单。
func loadScanOptionsForValidation(ctx context.Context, device string) map[string]ScanOption {
	optCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	opts, _, err := listScanOptions(optCtx, device)
	if err != nil {
		return nil
	}
	return opts
}

// validateScanMode 按任务书 3.1 校验提交的 mode:
//   - 设备上报了 list 型 mode:值必须原样出现在 values 里;
//   - 否则(探测失败/超时,或设备没上报 mode):退回 Color / Gray / Lineart 白名单;
//   - 两种情况都额外要求值匹配 scanModeValueRegexp。
func validateScanMode(mode string, opts map[string]ScanOption) error {
	if !validScanModeValue(mode) {
		return fmt.Errorf("mode 含非法字符，只允许字母数字开头，后续可含空格、点、下划线、加号、减号，最长 64 字符")
	}
	if opt, ok := opts["mode"]; ok && opt.Type == "list" && len(opt.Values) > 0 {
		for _, value := range opt.Values {
			if value == mode {
				return nil
			}
		}
		return fmt.Errorf("当前设备不支持扫描模式 %s，可选：%s", mode, strings.Join(opt.Values, "、"))
	}
	if !supportedScanModes[mode] {
		return fmt.Errorf("mode 只支持 Color / Gray / Lineart")
	}
	return nil
}

func scanLevelDisplayName(name string) string {
	switch name {
	case "brightness":
		return "亮度"
	case "contrast":
		return "对比度"
	default:
		return name
	}
}

// validateScanLevel 校验 brightness / contrast 是否落在设备上报的范围内。
// 设备上报 range 时按数值区间校验,上报 list 时按枚举值校验。
func validateScanLevel(name string, value int, opts map[string]ScanOption) error {
	label := scanLevelDisplayName(name)
	opt, ok := opts[name]
	if !ok {
		return fmt.Errorf("当前设备不支持%s调节", label)
	}
	switch opt.Type {
	case "range":
		if !isNumericScanValue(opt.Min) || !isNumericScanValue(opt.Max) {
			return fmt.Errorf("设备上报的%s范围无效", label)
		}
		minValue, minErr := strconv.ParseFloat(opt.Min, 64)
		maxValue, maxErr := strconv.ParseFloat(opt.Max, 64)
		if minErr != nil || maxErr != nil || float64(value) < minValue || float64(value) > maxValue {
			return fmt.Errorf("%s %d 超出设备范围 %s..%s", label, value, opt.Min, opt.Max)
		}
		return nil
	case "list":
		valueStr := strconv.Itoa(value)
		for _, allowed := range opt.Values {
			if allowed == valueStr {
				return nil
			}
		}
		return fmt.Errorf("%s %d 不在设备可选值 %s 内", label, value, strings.Join(opt.Values, "、"))
	default:
		return fmt.Errorf("设备上报的%s参数不是可调范围或可选值", label)
	}
}

// scanLevelMatchesDefault 判断提交值是否等于设备上报的默认值。相等时调用方
// 不追加参数,让 scanimage 使用驱动默认。
func scanLevelMatchesDefault(opt ScanOption, value int) bool {
	if opt.Default == "" {
		return false
	}
	if def, err := strconv.ParseFloat(opt.Default, 64); err == nil {
		return def == float64(value)
	}
	return opt.Default == strconv.Itoa(value)
}

// resolveScanTuning 校验并归一化 brightness / contrast。
// 设备选项拿不到时,带调节值的请求明确 400,避免把未校验的值交给子进程;
// 不带调节值的普通任务不受探测失败影响。
func resolveScanTuning(mode string, brightness, contrast *int, opts map[string]ScanOption) (scanTuning, error) {
	var tuning scanTuning
	if brightness != nil {
		if opts == nil {
			return scanTuning{}, fmt.Errorf("无法获取设备选项，暂时不能校验亮度；请不传 brightness 后重试")
		}
		if err := validateScanLevel("brightness", *brightness, opts); err != nil {
			return scanTuning{}, err
		}
		if !scanLevelMatchesDefault(opts["brightness"], *brightness) {
			value := *brightness
			tuning.Brightness = &value
		}
	}
	if contrast != nil {
		if opts == nil {
			return scanTuning{}, fmt.Errorf("无法获取设备选项，暂时不能校验对比度；请不传 contrast 后重试")
		}
		if err := validateScanLevel("contrast", *contrast, opts); err != nil {
			return scanTuning{}, err
		}
		// Lineart 不传对比度(部分后端会拒绝该参数)。
		if !strings.EqualFold(mode, "Lineart") && !scanLevelMatchesDefault(opts["contrast"], *contrast) {
			value := *contrast
			tuning.Contrast = &value
		}
	}
	return tuning, nil
}
