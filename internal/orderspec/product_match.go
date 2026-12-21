package orderspec

import (
	"encoding/json"
	"errors"
	"strings"
)

// ProductMatch 表达规则的商品名条件；零值保留旧规则按商品 ID 或全部商品匹配的行为。
type ProductMatch struct {
	// Mode 只允许 name；空值使用旧商品范围。
	Mode string `json:"product_match_mode"`
	// Name 是区分大小写的标题包含文本，首尾空白不参与匹配。
	Name string `json:"product_name"`
	// Spec 为 single 或 multi，以本地商品权威标志为准。
	Spec string `json:"product_spec"`
}

// ParseProductMatch 从 raw 规则 JSON 读取商品条件，返回配置或输入错误；不执行 I/O。
func ParseProductMatch(raw string) (ProductMatch, error) {
	// condition 保存严格类型的名称匹配配置。
	var condition ProductMatch
	if raw == "" {
		raw = "{}"
	}
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		return condition, errors.New("商品匹配配置必须是对象")
	}
	if json.Unmarshal([]byte(raw), &condition) != nil {
		return condition, errors.New("商品匹配配置无效")
	}
	condition.Name = strings.TrimSpace(condition.Name)
	if condition.Mode == "" {
		return condition, nil
	}
	if condition.Mode != "name" || condition.Name == "" || (condition.Spec != "single" && condition.Spec != "multi") {
		return condition, errors.New("名称匹配须填写商品名称并选择单规格或多规格")
	}
	return condition, nil
}

// MatchesTitle 判断 title 和 multi 本地商品事实是否满足名称条件；空标题拒绝匹配，不猜测商品事实。
func (condition ProductMatch) MatchesTitle(title string, multi bool) bool {
	return condition.Mode == "name" && title != "" && strings.Contains(title, condition.Name) && multi == (condition.Spec == "multi")
}
