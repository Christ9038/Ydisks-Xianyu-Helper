package ws

import (
	"encoding/json"
	"fmt"
	"strings"
)

// decodeSyncPayloads 解码单帧同步包中的全部条目并写入诊断记录，返回按平台原始顺序排列的业务消息。
// 每条解码结果单独记录一行，使 parsed_json 保持独立可解析（旧版聊天消息标识迁移依赖它）；
// 整帧原文只写在本帧的第一行，避免帧内 N 条 payload 把同一大帧重复写入诊断表。
func (c *Conn) decodeSyncPayloads(payloads []syncPayloadEntry, rawText string) []map[string]any {
	// decodedMessages 保存当前帧中成功解码的全部业务消息，保持平台条目的原始分发顺序。
	decodedMessages := make([]map[string]any, 0, len(payloads))
	// failureReasons 汇总当前帧中解密失败的条目原因，整帧只记录一行失败诊断。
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
	// recorder 是当前连接的诊断记录回调；未配置时为 nil。
	recorder := c.recorderSnapshot()
	if recorder == nil {
		return decodedMessages
	}
	// frameText 是尚未写入的整帧原文，写过一次后置空。
	frameText := rawText
	if len(failureReasons) > 0 {
		recorder("in", frameText, "", "decrypt_failed", strings.Join(failureReasons, "; "))
		frameText = ""
	}
	// decoded 是当前待记录的单条解码结果。
	for _, decoded := range decodedMessages {
		// encoded、err 分别保存诊断 JSON 序列化结果及错误。
		encoded, err := json.Marshal(decoded)
		if err != nil {
			continue
		}
		recorder("in", frameText, string(encoded), "decrypted", "")
		frameText = ""
	}
	return decodedMessages
}
