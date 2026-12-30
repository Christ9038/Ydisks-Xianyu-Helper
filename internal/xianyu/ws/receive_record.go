package ws

import (
	"encoding/json"
	"fmt"
	"strings"
)

// decodeSyncPayloads 解码单帧同步包中的全部条目，并按帧记录一次诊断结果。
// 返回按平台原始顺序排列的业务消息以及失败原因；整帧原文每帧最多写一次，
// 避免帧内 N 条 payload 把同一大帧重复写入诊断表造成存储放大。
func (c *Conn) decodeSyncPayloads(payloads []syncPayloadEntry, rawText string) ([]map[string]any, []string) {
	// decodedMessages 保存当前帧中成功解码的全部业务消息，保持平台条目的原始分发顺序。
	decodedMessages := make([]map[string]any, 0, len(payloads))
	// failureReasons 汇总当前帧中解密失败的条目原因，避免每个失败条目重复记录整帧原文。
	failureReasons := make([]string, 0)
	// payload 表示当前待校验及解码的同步包条目。
	for _, payload := range payloads {
		if !payload.valid {
			c.logger.Warn("同步推送条目格式无效", "entry_index", payload.index, "reason", payload.invalidReason)
			continue
		}
		// decoded 和 err 分别保存当前条目的业务对象及单条解密失败原因。
		decoded, err := decodeSyncData(payload.data)
		if err != nil {
			failureReasons = append(failureReasons, fmt.Sprintf("entry[%d]: %v", payload.index, err))
			c.logger.Warn("同步推送条目解密失败", "entry_index", payload.index, "err", err)
			continue
		}
		decodedMessages = append(decodedMessages, decoded)
	}
	// recorder 用于本次流程后续判断的recorder；整帧原文每帧最多记录一次。
	if recorder := c.recorderSnapshot(); recorder != nil {
		if len(failureReasons) > 0 {
			recorder("in", rawText, "", "decrypt_failed", strings.Join(failureReasons, "; "))
		}
		if len(decodedMessages) > 0 {
			// parsed 在单条时保持既有单对象格式，多条时以数组保留全部解码内容，
			// 兼容旧版聊天消息标识迁移对 parsed_json 的内容检索。
			var parsed any = decodedMessages
			if len(decodedMessages) == 1 {
				parsed = decodedMessages[0]
			}
			// b、e 分别保存诊断 JSON 序列化结果及错误。
			if b, e := json.Marshal(parsed); e == nil {
				recorder("in", rawText, string(b), "decrypted", "")
			}
		}
	}
	return decodedMessages, failureReasons
}
