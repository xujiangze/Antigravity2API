package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestQuotaPacingDefaults 验证额度配速默认开启、窗口 24 小时、配速比例 20%、提前量 2%，保存时不写入默认值
func TestQuotaPacingDefaults(t *testing.T) {
	isolateEnv(t)
	path := filepath.Join(t.TempDir(), ".env")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.QuotaPacing || cfg.QuotaPacingWindow != 24*time.Hour || cfg.QuotaPacingPercent != 20 || cfg.QuotaPacingHeadroomPercent != 2 {
		t.Fatalf("cfg = %+v", cfg)
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf(".env = %q, %v", data, err)
	}
}

// TestQuotaPacingRoundTrip 验证自定义的配速项按 Keys 顺序保存后读回同一配置
func TestQuotaPacingRoundTrip(t *testing.T) {
	isolateEnv(t)
	path := filepath.Join(t.TempDir(), ".env")
	cfg := Default()
	cfg.QuotaPacing, cfg.QuotaPacingWindow, cfg.QuotaPacingPercent, cfg.QuotaPacingHeadroomPercent = false, 12*time.Hour, 10, 1
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed := cfg.Changed(loaded); len(changed) != 0 {
		t.Fatalf("读回后不同的项: %v", changed)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "QUOTA_PACING=false\nQUOTA_PACING_WINDOW=12h\nQUOTA_PACING_PERCENT=10\nQUOTA_PACING_HEADROOM_PERCENT=1\n" {
		t.Fatalf(".env = %q, %v", data, err)
	}
}

// TestQuotaPacingInvalidValues 验证取值无效的配速项按默认值加载并记入 Invalid，提前量不小于比例时两项都回到默认值
func TestQuotaPacingInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		content string
		keys    []string
	}{
		{"窗口不是整小时", "QUOTA_PACING_WINDOW=90m\n", []string{"QUOTA_PACING_WINDOW"}},
		{"窗口超过一周", "QUOTA_PACING_WINDOW=200h\n", []string{"QUOTA_PACING_WINDOW"}},
		{"比例超出范围", "QUOTA_PACING_PERCENT=101\n", []string{"QUOTA_PACING_PERCENT"}},
		{"提前量不小于比例", "QUOTA_PACING_PERCENT=5\nQUOTA_PACING_HEADROOM_PERCENT=5\n", []string{"QUOTA_PACING_PERCENT", "QUOTA_PACING_HEADROOM_PERCENT"}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			isolateEnv(t)
			path := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(path, []byte(item.content), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			defaults := Default()
			if cfg.QuotaPacingWindow != defaults.QuotaPacingWindow || cfg.QuotaPacingPercent != defaults.QuotaPacingPercent || cfg.QuotaPacingHeadroomPercent != defaults.QuotaPacingHeadroomPercent {
				t.Fatalf("cfg = %+v", cfg)
			}
			keys := make([]string, len(cfg.Invalid))
			for index, invalid := range cfg.Invalid {
				keys[index] = invalid.Key
			}
			if !slices.Equal(keys, item.keys) {
				t.Fatalf("invalid keys = %v", keys)
			}
		})
	}
}

// TestQuotaPacingValidate 验证配置校验拒绝无效的配速项
func TestQuotaPacingValidate(t *testing.T) {
	cases := map[string]func(*Config){
		"配速窗口不是整小时": func(c *Config) { c.QuotaPacingWindow = 90 * time.Minute },
		"配速窗口为零":    func(c *Config) { c.QuotaPacingWindow = 0 },
		"配速窗口超过一周":  func(c *Config) { c.QuotaPacingWindow = MaxPacingWindow + time.Hour },
		"配速比例为零":    func(c *Config) { c.QuotaPacingPercent = 0 },
		"配速比例超过一百":  func(c *Config) { c.QuotaPacingPercent = 101 },
		"提前量为负":     func(c *Config) { c.QuotaPacingHeadroomPercent = -1 },
		"提前量不小于比例":  func(c *Config) { c.QuotaPacingHeadroomPercent = c.QuotaPacingPercent },
	}
	for name, mutate := range cases {
		cfg := Default()
		mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: 被接受", name)
		}
	}
}
