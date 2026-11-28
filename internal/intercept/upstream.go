package intercept

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
)

// RefusalOrigin 区分上游拒答的来源类型
type RefusalOrigin string

const (
	// OriginBare429 表示无 ErrorInfo 与恢复时刻且本地确认账号有余量的 429 内容拒绝
	OriginBare429 RefusalOrigin = "bare_429"
	// OriginPromptFeedback 表示上游输入级安全或屏蔽词拒绝
	OriginPromptFeedback RefusalOrigin = "prompt_feedback"
	// OriginContentPolicy 表示生成阶段或流式半途被内容安全策略中断（不含 RECITATION）
	OriginContentPolicy RefusalOrigin = "content_policy"
	// OriginUsagePolicy 表示 Claude 或三方模型返回的 Usage Policy / content_filter 拒答
	OriginUsagePolicy RefusalOrigin = "usage_policy"
)

// UpstreamRefusal 描述一次被识别为提示词或内容违规的上游拒答
type UpstreamRefusal struct {
	Origin  RefusalOrigin
	Code    string
	Message string
}

var usagePolicyPhrases = []string{
	"usage policy",
	"acceptable use policy",
	"legal/aup",
	"unable to respond to this request",
	"violates our usage policy",
	"content_policy",
	"content_filter",
	"cyber_policy",
	"moderation_blocked",
	"safety_violation",
}

// ClassifyUpstreamRefusal 判断上游错误是否属于应沉淀进拒答缓存并停止换号的上游拒答
// quotaAvailable 表示本地已知当前尝试账户的对应额度组仍有剩余额度（未知时按 true 计）
func ClassifyUpstreamRefusal(err error, quotaAvailable bool) (UpstreamRefusal, bool) {
	if err == nil {
		return UpstreamRefusal{}, false
	}

	var feedback *antigravity.PromptFeedbackError
	if errors.As(err, &feedback) {
		reason := strings.ToUpper(strings.TrimSpace(feedback.Reason))
		return UpstreamRefusal{
			Origin:  OriginPromptFeedback,
			Code:    reason,
			Message: feedback.Error(),
		}, true
	}

	var policy *antigravity.ContentPolicyError
	if errors.As(err, &policy) {
		reason := strings.ToUpper(strings.TrimSpace(policy.Reason))
		// 排除代码或图片背诵（模型输出偶发重合而非恶意提示词）
		if reason == "RECITATION" || reason == "IMAGE_RECITATION" {
			return UpstreamRefusal{}, false
		}
		return UpstreamRefusal{
			Origin:  OriginContentPolicy,
			Code:    reason,
			Message: policy.Error(),
		}, true
	}

	var restricted *antigravity.AccountRestrictedError
	if errors.As(err, &restricted) {
		// 账户自身受限，绝不归因于当前提示词
		return UpstreamRefusal{}, false
	}

	var upstream *antigravity.UpstreamError
	if !errors.As(err, &upstream) {
		return UpstreamRefusal{}, false
	}

	// 无原因 429 且本地确认对应额度桶未耗尽
	if upstream.ContentRejected() && quotaAvailable {
		_, msg := upstream.Message()
		return UpstreamRefusal{
			Origin:  OriginBare429,
			Code:    "CONTENT_REJECTED_429",
			Message: msg,
		}, true
	}

	// 排除账号级 401/403（待验证、无订阅许可或账号自身违反服务条款被封）
	if upstream.Status == http.StatusUnauthorized || upstream.Status == http.StatusForbidden {
		return UpstreamRefusal{}, false
	}

	status, message := upstream.Message()
	reason := strings.ToUpper(strings.TrimSpace(upstream.Reason()))
	switch reason {
	case "SAFETY", "PROHIBITED_CONTENT", "BLOCKLIST":
		return UpstreamRefusal{
			Origin:  OriginPromptFeedback,
			Code:    reason,
			Message: message,
		}, true
	}

	lowerMsg := strings.ToLower(message)
	lowerType := strings.ToLower(upstream.AnthropicType())
	if lowerType == "policy_blocked" || lowerType == "content_policy_error" {
		return UpstreamRefusal{
			Origin:  OriginUsagePolicy,
			Code:    strings.ToUpper(lowerType),
			Message: message,
		}, true
	}
	for _, phrase := range usagePolicyPhrases {
		if strings.Contains(lowerMsg, phrase) {
			code := status
			if code == "" {
				code = "USAGE_POLICY"
			}
			return UpstreamRefusal{
				Origin:  OriginUsagePolicy,
				Code:    code,
				Message: message,
			}, true
		}
	}
	return UpstreamRefusal{}, false
}
