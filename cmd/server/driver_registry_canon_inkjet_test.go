package main

import "testing"

// canon-inkjet 用厂商 PPD 覆盖喷墨机，canon-ufr2 / canon-capt 继续覆盖激光机。
// 三者靠 MatchPatterns 的机型前缀区分，错了会让用户看到错误的安装按钮。
func TestMatchDriverForPrinterCanonIJ(t *testing.T) {
	cases := []struct{ model, want string }{
		// 喷墨：PIXMA / MAXIFY
		{"Canon G5080 series", "canon-inkjet"},
		{"Canon GX7080 series", "canon-inkjet"},
		{"Canon GM4080 series", "canon-inkjet"},
		{"Canon TS5380 series", "canon-inkjet"},
		{"Canon TR9530 series", "canon-inkjet"},
		{"Canon MG3680 series", "canon-inkjet"},
		{"Canon MB5180 series", "canon-inkjet"},
		{"Canon iB4120 series", "canon-inkjet"},
		{"Canon XK100 series", "canon-inkjet"},
		{"Canon MAXIFY GX5070", "canon-inkjet"},
		{"Canon PIXMA G6080", "canon-inkjet"},
		// 激光：不能被喷墨规则抢走
		{"Canon LBP6230dn", "canon-ufr2"},
		{"Canon LBP2900", "canon-capt"},
		{"Canon MF645Cx", "canon-ufr2"},
		{"Canon iR-ADV C5535", "canon-ufr2"},
		{"Canon imageCLASS MF264dw", "canon-ufr2"},
		{"Canon i-SENSYS LBP7100Cn", "canon-ufr2"},
	}

	for _, c := range cases {
		d := matchDriverForPrinter(c.model)
		if d == nil {
			t.Errorf("%q: no driver matched, want %s", c.model, c.want)
			continue
		}
		if d.Name != c.want {
			t.Errorf("%q: matched %s, want %s", c.model, d.Name, c.want)
		}
	}
}

// Canon 只发布 amd64/arm64/i386/mips64el 的 cnijfilter2 deb，没有 32 位 ARM
// 二进制：注册表必须把 armhf 排除在外，否则网页会给 armhf 用户一个点了报错
// （exit 3）的按钮。
func TestCanonIJDriverArch(t *testing.T) {
	d := findDriverByName("canon-inkjet")
	if d == nil {
		t.Fatal("canon-inkjet not registered")
	}
	if d.NeedCompile {
		t.Error("canon-inkjet installs a prebuilt deb, NeedCompile must be false")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if !driverSupportsArch(*d, arch) {
			t.Errorf("canon-inkjet should support %s", arch)
		}
	}
	for _, arch := range []string{"armhf", "i386", "mips64el"} {
		if driverSupportsArch(*d, arch) {
			t.Errorf("canon-inkjet must not claim %s support", arch)
		}
	}
}
