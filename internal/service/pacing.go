package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/Mag1cFall/Antigravity2API/internal/auth"
	"github.com/Mag1cFall/Antigravity2API/internal/balancer"
	"github.com/Mag1cFall/Antigravity2API/internal/requestdb"
)

const (
	// pacingPausesFile 是 RUNTIME_DIR 下保存各账户配速暂停截止时间的文件，服务重启后恢复
	pacingPausesFile = "pacing.json"
	// MaxPacingPause 是一次配速暂停的最长时长，与最长的配速窗口一致
	MaxPacingPause = 7 * 24 * time.Hour
)

// pacingOverride 把账户的额度配速设置转为账户池的覆盖
func pacingOverride(record auth.Account) balancer.PacingOverride {
	override := balancer.PacingOverride{Mode: balancer.PacingInherit}
	switch record.PacingMode {
	case auth.PacingCustom:
		override.Mode, override.Window, override.Percent = balancer.PacingCustom, time.Duration(record.PacingWindow)*time.Hour, record.PacingPercent
	case auth.PacingOff:
		override.Mode = balancer.PacingOff
	}
	return override
}

// quotaReads 把账本中按时间升序的额度快照按读取时刻还原为额度摘要
func quotaReads(snapshots []requestdb.QuotaSnapshot) []balancer.QuotaRead {
	var reads []balancer.QuotaRead
	for len(snapshots) > 0 {
		at, same := snapshots[0].Time, snapshots[:1]
		for len(same) < len(snapshots) && snapshots[len(same)].Time.Equal(at) {
			same = same[:len(same)+1]
		}
		if read, ok := latestQuota(same); ok {
			reads = append(reads, balancer.QuotaRead{At: at, Summary: read.summary})
		}
		snapshots = snapshots[len(same):]
	}
	return reads
}

// PausePacing 把账户的额度配速暂停到 until 并保存，期间该账户照常调度、窗口内花费照常累计
func (s *Service) PausePacing(ctx context.Context, id string, until time.Time) {
	until = until.Round(0)
	s.pool.PausePacing(id, until)
	s.savePacingPauses()
	slog.InfoContext(ctx, fmt.Sprintf("配速暂停 | 截止=%s", until.Format(time.RFC3339)), "source", id)
}

// ResumePacing 结束账户的额度配速暂停并保存，返回之前是否在暂停中
func (s *Service) ResumePacing(ctx context.Context, id string) bool {
	if !s.pool.ResumePacing(id) {
		return false
	}
	s.savePacingPauses()
	slog.InfoContext(ctx, "已恢复配速", "source", id)
	return true
}

// savePacingPauses 把各账户尚未到期的配速暂停写入 RUNTIME_DIR/pacing.json，同时只有一次读取与写入
func (s *Service) savePacingPauses() {
	s.saving.Lock()
	defer s.saving.Unlock()
	data, err := json.Marshal(s.pool.PacingPauses())
	if err == nil {
		err = os.WriteFile(filepath.Join(s.live.Load().RuntimeDir, pacingPausesFile), data, 0o600)
	}
	if err != nil {
		slog.Warn("保存配速暂停失败 | 错误="+err.Error(), "source", "service")
	}
}
