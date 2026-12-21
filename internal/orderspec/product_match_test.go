package orderspec

import "testing"

// TestProductMatchConfiguration 验证标题包含约定、单多规格区分与损坏配置拒绝。
func TestProductMatchConfiguration(t *testing.T) {
	// condition、err 保存显式名称规则解析结果。
	condition, err := ParseProductMatch(`{"product_match_mode":"name","product_name":" VIP ","product_spec":"multi"}`)
	if err != nil || !condition.MatchesTitle("年卡VIP", true) || condition.MatchesTitle("vip", true) || condition.MatchesTitle("VIP", false) || condition.MatchesTitle("", true) {
		t.Fatal("名称或规格条件不符合约定")
	}
	// raw 为必须拒绝而不能扩大范围的无效配置。
	for _, raw := range []string{`null`, `[]`, `{"product_match_mode":"other"}`, `{"product_match_mode":"name","product_name":""}`, `{"product_match_mode":"name","product_name":"VIP","product_spec":"unknown"}`, `{"product_match_mode":1}`} {
		if /* err 是无效配置的解析结果。 */ _, err := ParseProductMatch(raw); err == nil {
			t.Fatalf("应拒绝配置 %s", raw)
		}
	}
	if /* err 是旧规则配置的兼容解析结果。 */ _, err := ParseProductMatch(`{"allow_all_items":true}`); err != nil {
		t.Fatal(err)
	}
}
