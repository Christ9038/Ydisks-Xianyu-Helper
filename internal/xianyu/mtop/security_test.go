package mtop

import (
	"encoding/json"
	"testing"
)

// TestParseViolation 用真实接口响应验证 parseViolation 的字段映射与状态枚举。
func TestParseViolation(t *testing.T) {
	// punishing 是处罚中记录（status=0）的真实响应片段。
	punishing := `{
	  "punishId": 1206345041129,
	  "punishTitle": "7天内无法发布商品及互动信息",
	  "punishReason": null,
	  "punishResult": "立即下架全部商品; 立即闲鱼违规通知",
	  "point": 0,
	  "pointPunish": 1,
	  "punishTime": 1797654059000,
	  "punishEndTime": 1798258859000,
	  "status": 0,
	  "ruleCode": "jslmyy_2sxz_xqzjd_62_7tnwffbspjhdxx_o",
	  "viewConfig": {
	    "viewConfig": {
	      "punishTitleFromPc": "严重违规或多次重复违规",
	      "punishReasonFromPc": "因严重违规或多次重复违规，闲气值被扣分达到 80 分（含）以下",
	      "punishResultFromPc": "下架全部商品，拉停所有直播中/暂停/中断的直播间"
	    }
	  }
	}`
	// raw 是解析后的平台条目。
	var raw map[string]any
	// err 保存 JSON 解析错误。
	if err := json.Unmarshal([]byte(punishing), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// v 是解析出的违规记录。
	v := parseViolation(raw)
	if v.Status != ViolationStatusPunishing {
		t.Errorf("status = %d, want %d", v.Status, ViolationStatusPunishing)
	}
	if v.StatusText != "处罚中" {
		t.Errorf("statusText = %q, want 处罚中", v.StatusText)
	}
	if v.PunishID != "1206345041129" {
		t.Errorf("punishID = %q", v.PunishID)
	}
	if v.Title != "严重违规或多次重复违规" {
		t.Errorf("title = %q（应优先取 PC 展示文案）", v.Title)
	}
	if v.Reason != "因严重违规或多次重复违规，闲气值被扣分达到 80 分（含）以下" {
		t.Errorf("reason = %q", v.Reason)
	}
	if v.Impact != "下架全部商品，拉停所有直播中/暂停/中断的直播间" {
		t.Errorf("impact = %q", v.Impact)
	}
	if v.Point != 0 {
		t.Errorf("point = %d, want 0（闲气值扣分取 point 字段，不取 pointPunish）", v.Point)
	}
	if v.PunishTime != 1797654059000 {
		t.Errorf("punishTime = %d", v.PunishTime)
	}
}

// TestParseViolationFinished 验证处罚完结记录（status=1）在无 viewConfig 时回退顶层字段。
func TestParseViolationFinished(t *testing.T) {
	// finished 是处罚完结记录的真实响应片段。
	finished := `{
	  "punishId": "1206917372778",
	  "punishTitle": "发布涉嫌出售盗版商品",
	  "punishReason": "闲鱼平台目前收到权利人发起侵权投诉",
	  "punishResult": "删除商品; 闲鱼违规通知",
	  "point": 0,
	  "punishTime": 1766536930000,
	  "status": 1
	}`
	// raw 是解析后的平台条目。
	var raw map[string]any
	// err 保存 JSON 解析错误。
	if err := json.Unmarshal([]byte(finished), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// v 是解析出的违规记录。
	v := parseViolation(raw)
	if v.Status != ViolationStatusFinished || v.StatusText != "处罚完结" {
		t.Errorf("status/statusText = %d/%q, want 处罚完结", v.Status, v.StatusText)
	}
	if v.Title != "发布涉嫌出售盗版商品" {
		t.Errorf("title = %q", v.Title)
	}
	if v.Point != 0 {
		t.Errorf("point = %d, want 0", v.Point)
	}
}

// TestViolationStatusText 验证状态枚举到中文文案的映射。
func TestViolationStatusText(t *testing.T) {
	// cases 是状态值到期望文案的映射。
	cases := map[int]string{
		ViolationStatusPunishing: "处罚中",
		ViolationStatusFinished:  "处罚完结",
		ViolationStatusPending:   "待处罚",
		999:                      "未知",
	}
	// status, want 是当前遍历的状态值与期望文案。
	for status, want := range cases {
		// got 保存状态值映射出的中文文案。
		if got := violationStatusText(status); got != want {
			t.Errorf("violationStatusText(%d) = %q, want %q", status, got, want)
		}
	}
}
