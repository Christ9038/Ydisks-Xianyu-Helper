package protocol

import (
	"bytes"
	"testing"
)

// TestMsgpackRejectsHostilePayloads 验证伪造长度、过深嵌套和容器键返回错误而不是崩溃或大量分配内存。
func TestMsgpackRejectsHostilePayloads(t *testing.T) {
	// payloads 是各类非法载荷。
	payloads := map[string][]byte{
		"数组长度超过数据":  {0xdd, 0xff, 0xff, 0xff, 0xff},
		"map长度超过数据": {0xdf, 0xff, 0xff, 0xff, 0xff, 0x01, 0x01},
		"字符串长度超过数据": {0xdb, 0xff, 0xff, 0xff, 0xff},
		"嵌套过深":      append(bytes.Repeat([]byte{0x91}, 100000), 0x01),
		"数组作为键":     {0x81, 0x91, 0x01, 0x01},
		"map作为键":    {0x81, 0x81, 0x01, 0x01, 0x01},
	}
	// name、payload 是当前非法载荷。
	for name, payload := range payloads {
		if _, err := (&msgpackDecoder{data: payload}).decodeValue(); err == nil { // err 应报告载荷非法。
			t.Fatalf("%s 应报错", name)
		}
	}
	// value、err 是二进制键的解码结果，键按文本保存。
	value, err := (&msgpackDecoder{data: []byte{0x81, 0xc4, 0x01, 'k', 0x01}}).decodeValue()
	if err != nil || value.(map[any]any)["k"] != int64(1) {
		t.Fatalf("二进制键应转为文本: %v %v", value, err)
	}
	// 同层多个容器不累计深度。
	if _, err := (&msgpackDecoder{data: append([]byte{0xdc, 0x00, 0xc8}, bytes.Repeat([]byte{0x90}, 200)...)}).decodeValue(); err != nil { // err 应为空。
		t.Fatal(err)
	}
}
