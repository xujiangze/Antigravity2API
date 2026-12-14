package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestQuotaPacingDefaults 验证额度配速默认开启、回落速率 1 点/小时、停派水位 20%、恢复水位 15%，保存时不写入默认值
func TestQuotaPacingDefaults(t *testing.T) {
	isolateEnv(t)
	path := filepath.Join(t.TempDir(), ".env")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.QuotaPacing || cfg.QuotaPacingRate != 1 || cfg.QuotaPacingStopPercent != 20 || cfg.QuotaPacingResumePercent != 15 {
		t.Fatalf("cfg = %+v", cfg)
	}
	if len(cfg.Deprecated) != 0 {
		t.Fatalf("默认配置的废弃项 = %v", cfg.Deprecated)
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf(".env = %q, %v", data, err)
	}
}

// TestQuotaPacingRoundTrip 验证自定义的配速项按 Keys 顺序保存后读回同一配置，小数速率只保留一位
func TestQuotaPacingRoundTrip(t *testing.T) {
	isolateEnv(t)
	path := filepath.Join(t.TempDir(), ".env")
	cfg := Default()
	cfg.QuotaPacing, cfg.QuotaPacingRate, cfg.QuotaPacingStopPercent, cfg.QuotaPacingResumePercent = false, 0.5, 10, 4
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
	if data, err := os.ReadFile(path); err != nil || string(data) != "QUOTA_PACING=false\nQUOTA_PACING_RATE=0.5\nQUOTA_PACING_STOP_PERCENT=10\nQUOTA_PACING_RESUME_PERCENT=4\n" {
		t.Fatalf(".env = %q, %v", data, err)
	}
	if loaded, err := Load(writeEnv(t, "QUOTA_PACING_RATE=1.26\n")); err != nil || loaded.QuotaPacingRate != 1.3 {
		t.Fatalf("小数速率读回 = %v, %v，期望四舍五入到 1.3", loaded.QuotaPacingRate, err)
	}
}

// TestQuotaPacingInvalidValues 验证取值无效的配速项按默认值加载并记入 Invalid，恢复水位不小于停派水位时两项都回到默认值
func TestQuotaPacingInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		content string
		keys    []string
	}{
		{"回落速率过慢", "QUOTA_PACING_RATE=0.1\n", []string{"QUOTA_PACING_RATE"}},
		{"回落速率过快", "QUOTA_PACING_RATE=48\n", []string{"QUOTA_PACING_RATE"}},
		{"回落速率不是数字", "QUOTA_PACING_RATE=fast\n", []string{"QUOTA_PACING_RATE"}},
		{"停派水位超出范围", "QUOTA_PACING_STOP_PERCENT=101\n", []string{"QUOTA_PACING_STOP_PERCENT"}},
		{"恢复水位不小于停派水位", "QUOTA_PACING_STOP_PERCENT=5\nQUOTA_PACING_RESUME_PERCENT=5\n", []string{"QUOTA_PACING_STOP_PERCENT", "QUOTA_PACING_RESUME_PERCENT"}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			isolateEnv(t)
			cfg, err := Load(writeEnv(t, item.content))
			if err != nil {
				t.Fatal(err)
			}
			defaults := Default()
			if cfg.QuotaPacingRate != defaults.QuotaPacingRate || cfg.QuotaPacingStopPercent != defaults.QuotaPacingStopPercent || cfg.QuotaPacingResumePercent != defaults.QuotaPacingResumePercent {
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

// TestQuotaPacingDeprecatedKeys 验证旧版配速键出现在 env 文件或环境变量中时记入 Deprecated、不参与读取，保存时被去掉
func TestQuotaPacingDeprecatedKeys(t *testing.T) {
	isolateEnv(t)
	path := writeEnv(t, "QUOTA_PACING_WINDOW=24h\nQUOTA_PACING_PERCENT=20\nQUOTA_PACING_HEADROOM_PERCENT=2\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Deprecated, deprecatedKeys) {
		t.Fatalf("Deprecated = %v", cfg.Deprecated)
	}
	if cfg.QuotaPacingRate != 1 || cfg.QuotaPacingStopPercent != 20 || cfg.QuotaPacingResumePercent != 15 {
		t.Fatalf("旧键影响了新配置: %+v", cfg)
	}
	t.Setenv("QUOTA_PACING_PERCENT", "20")
	if cfg, err := Load(path); err != nil || !slices.Equal(cfg.Deprecated, deprecatedKeys) {
		t.Fatalf("环境变量中的废弃项 = %v, %v", cfg.Deprecated, err)
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("保存后 .env = %q, %v", data, err)
	}
}

// TestQuotaPacingValidate 验证配置校验拒绝无效的配速项
func TestQuotaPacingValidate(t *testing.T) {
	cases := map[string]func(*Config){
		"回落速率为零":      func(c *Config) { c.QuotaPacingRate = 0 },
		"回落速率过慢":      func(c *Config) { c.QuotaPacingRate = MinPacingRate - 0.1 },
		"回落速率过快":      func(c *Config) { c.QuotaPacingRate = MaxPacingRate + 0.1 },
		"停派水位为零":      func(c *Config) { c.QuotaPacingStopPercent = 0 },
		"停派水位超过一百":    func(c *Config) { c.QuotaPacingStopPercent = 101 },
		"恢复水位为负":      func(c *Config) { c.QuotaPacingResumePercent = -1 },
		"恢复水位不小于停派水位": func(c *Config) { c.QuotaPacingResumePercent = c.QuotaPacingStopPercent },
	}
	for name, mutate := range cases {
		cfg := Default()
		mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: 被接受", name)
		}
	}
}

// writeEnv 在临时目录写一份 env 文件并返回路径
func writeEnv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
