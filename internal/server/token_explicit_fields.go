package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"xianyu-go/internal/auth"
)

// decodeSwitchRequest 解码开关类请求；失败时直接写出 400 并返回 false。
// 这些请求体用零值表达“关闭”或“清除”，漏传或写错字段名会静默改掉设置，
// 因此访问令牌请求必须显式给出 required 中的每个字段；浏览器会话保持原有兼容行为。
func decodeSwitchRequest(w http.ResponseWriter, r *http.Request, target any, required ...string) bool {
	// body、readErr 保存限长读取的请求体；超限由随后的 decodeJSON 拒绝。
	body, readErr := io.ReadAll(io.LimitReader(r.Body, maxJSONRequestBytes+1))
	if readErr != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if decodeJSON(r, target) != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return false
	}
	if auth.APIKeyFromContext(r.Context()) == nil {
		return true
	}
	// fields 是请求体顶层字段；解码已成功，非对象值会得到空映射。
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(body, &fields)
	// name 是当前必须显式提供的字段名。
	for _, name := range required {
		// value、present 保存字段原文及是否出现。
		if value, present := fields[name]; !present || string(value) == "null" {
			writeErr(w, http.StatusBadRequest, "访问令牌请求必须显式提供字段 "+name)
			return false
		}
	}
	return true
}
