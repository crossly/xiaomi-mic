package i18n

import (
	"slices"
	"strings"
	"testing"
)

func TestTranslationParity(t *testing.T) {
	enTable := translations[LangEn]
	zhTable := translations[LangZhHans]

	if len(enTable) == 0 {
		t.Fatal("English translation table is empty")
	}

	var missingInZh []string
	for k, v := range enTable {
		if strings.TrimSpace(v) == "" {
			t.Errorf("English translation for %q is empty", k)
		}
		zhVal, ok := zhTable[k]
		if !ok {
			missingInZh = append(missingInZh, k)
			continue
		}
		if strings.TrimSpace(zhVal) == "" {
			t.Errorf("zh-Hans translation for %q is empty", k)
		}
	}

	var extraInZh []string
	for k := range zhTable {
		if _, ok := enTable[k]; !ok {
			extraInZh = append(extraInZh, k)
		}
	}

	slices.Sort(missingInZh)
	slices.Sort(extraInZh)

	if len(missingInZh) > 0 {
		t.Errorf("keys missing in zh-Hans: %v", missingInZh)
	}
	if len(extraInZh) > 0 {
		t.Errorf("extra keys in zh-Hans not present in en: %v", extraInZh)
	}
}

func TestResolveExplicit(t *testing.T) {
	if got := Resolve(LangZhHans); got != LangZhHans {
		t.Fatalf("Resolve(LangZhHans) = %q, want %q", got, LangZhHans)
	}
	if got := Resolve(LangEn); got != LangEn {
		t.Fatalf("Resolve(LangEn) = %q, want %q", got, LangEn)
	}
}

func TestResolveSystemFromEnv(t *testing.T) {
	t.Cleanup(resetLocaleCacheForTest)

	cases := []struct {
		name string
		env  map[string]string
		want Lang
	}{
		{
			name: "LC_ALL zh_CN",
			env:  map[string]string{"LC_ALL": "zh_CN.UTF-8", "LC_MESSAGES": "", "LANG": "en_US.UTF-8"},
			want: LangZhHans,
		},
		{
			name: "LANG zh-Hans",
			env:  map[string]string{"LC_ALL": "", "LC_MESSAGES": "", "LANG": "zh-Hans"},
			want: LangZhHans,
		},
		{
			name: "LANG en_US",
			env:  map[string]string{"LC_ALL": "", "LC_MESSAGES": "", "LANG": "en_US.UTF-8"},
			want: LangEn,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetLocaleCacheForTest()
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := Resolve(LangSystem); got != tc.want {
				t.Fatalf("Resolve(LangSystem) = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseAppleLanguages(t *testing.T) {
	rawZh := "(\n    \"zh-Hans-CN\",\n    \"en-US\"\n)"
	if lang, ok := parseAppleLanguages(rawZh); !ok || lang != LangZhHans {
		t.Fatalf("parseAppleLanguages(zh) = (%q, %v), want (%q, true)", lang, ok, LangZhHans)
	}

	rawEn := "(\n    \"en-GB\",\n    \"zh-Hans-CN\"\n)"
	if lang, ok := parseAppleLanguages(rawEn); !ok || lang != LangEn {
		t.Fatalf("parseAppleLanguages(en) = (%q, %v), want (%q, true)", lang, ok, LangEn)
	}
}

func TestTAndTf(t *testing.T) {
	if got := T(LangEn, "perm.accessibility"); got != "Accessibility (Device Control & Data Access)" {
		t.Fatalf("unexpected en accessibility label: %q", got)
	}
	if got := T(LangZhHans, "perm.accessibility"); got != "辅助功能（设备控制和数据访问）" {
		t.Fatalf("unexpected zh-Hans accessibility label: %q", got)
	}
	if got := T(LangEn, "nonexistent.key"); got != "nonexistent.key" {
		t.Fatalf("expected missing key fallback to key, got %q", got)
	}
	if got := Tf(LangEn, "overview.battery_level", 85); got != "85%" {
		t.Fatalf("Tf = %q, want 85%%", got)
	}
}
