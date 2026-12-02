package engine

import "testing"

// TestExtractImageObservationContentInboundFrame 验证买家入站图片帧（contentType=2，image.url 直挂，无 pics 数组）
// 也能提取到公网 URL，避免回显帧走 pics、入站帧走 url 导致的看图断链。
func TestExtractImageObservationContentInboundFrame(t *testing.T) {
	// frame 模拟闲鱼买家入站图片帧载荷（无 pics 数组，直接挂载 image.url）。
	frame := map[string]any{
		"1": map[string]any{
			"10": map[string]any{
				"reminderContent": "[图片]",
			},
		},
		"content": map[string]any{
			"contentType": "2",
			"image": map[string]any{
				"url": "https://img.alicdn.com/imgextra/i3/3818915601/test-inbound.jpg",
			},
		},
	}
	// got 保存提取结果。
	got := extractImageObservationContent(frame)
	if got != "https://img.alicdn.com/imgextra/i3/3818915601/test-inbound.jpg" {
		t.Fatalf("入站帧 URL 提取失败: %q", got)
	}
}

// TestExtractImageObservationContentEchoFramePreserved 确认发送回显帧（image.pics[].url）路径不受影响。
func TestExtractImageObservationContentEchoFramePreserved(t *testing.T) {
	// frame 模拟发送回显图片帧载荷（走 image.pics[].url）。
	frame := map[string]any{
		"1": map[string]any{
			"10": map[string]any{"reminderContent": "[图片]"},
		},
		"content": map[string]any{
			"contentType": "2",
			"image": map[string]any{
				"pics": []any{
					map[string]any{"url": "https://img.alicdn.com/echo/pic1.jpg"},
				},
			},
		},
	}
	// got 保存提取结果。
	got := extractImageObservationContent(frame)
	if got != "https://img.alicdn.com/echo/pic1.jpg" {
		t.Fatalf("回显帧 URL 提取回归: %q", got)
	}
}
