package prompt

// Tier 为系统提示档位
type Tier string

const (
	// TierFull 保留官方全部段与 user 轮包装
	TierFull Tier = "full"
	// TierMedium 保留 identity、guidelines、communication_style 三段与 user 轮包装
	TierMedium Tier = "medium"
	// TierAggressive 只保留 identity 段，user 轮不包装
	TierAggressive Tier = "aggressive"
	// TierCustom 使用 Custom 的两个模板
	TierCustom Tier = "custom"
)

// Placement 为客户端系统提示 C 在发往上游的请求中的位置
type Placement string

const (
	// PlacementSystem 把 C 接在 system 模板输出的末尾
	PlacementSystem Placement = "system"
	// PlacementUser 把 C 放到首个带文本的 user 轮文本的最前面，systemInstruction 只含官方段
	PlacementUser Placement = "user"
)

// Placements 为 Placement 的全部取值
var Placements = []Placement{PlacementSystem, PlacementUser}

// Custom 为一档的 system 模板与 user 模板原文，User 为空时 user 轮不包装
type Custom struct {
	System string `json:"system"`
	User   string `json:"user"`
}
