package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"xianyu-go/internal/netguard"
)

// downloadImageURL 是测试使用的远程图片下载器，用于给 LoadBatchPublishImages 注入下载依赖；
// 生产下载器在 internal/composition，二者行为一致，出站范围均遵循“限制出站只访问公网”开关。
func downloadImageURL(ctx context.Context, rawURL string) ([]byte, string, error) {
	// req、err 用于本次流程后续判断的req、err
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Hostname() == "" {
		return nil, "", fmt.Errorf("图片 URL 无效: %s", rawURL)
	}
	// client 用于本次流程后续判断的client
	client := publicHTTPClient()
	// resp、err 用于本次流程后续判断的resp、err
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("下载图片失败: %s", rawURL)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("下载图片失败: %s HTTP %d", rawURL, resp.StatusCode)
	}
	// data、err 用于本次流程后续判断的data、err
	data, err := io.ReadAll(io.LimitReader(resp.Body, (10<<20)+1))
	if err != nil {
		return nil, "", fmt.Errorf("读取远程图片失败: %s", rawURL)
	}
	if len(data) > 10<<20 {
		return nil, "", fmt.Errorf("远程图片不能超过 10 MiB: %s", rawURL)
	}
	// contentType 用于本次流程后续判断的内容类型
	contentType := resp.Header.Get("Content-Type")
	if // i 用于本次流程后续判断的i
	i := strings.Index(contentType, ";"); i >= 0 {
		contentType = contentType[:i]
	}
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(contentType, "image/") {
		return nil, "", fmt.Errorf("远程文件不是图片: %s", rawURL)
	}
	return data, contentType, nil
}

// publicHTTPClient 返回遵循出站策略开关的 HTTP 客户端：开关开启时拒绝本机和内网地址，默认关闭时不限制。
func publicHTTPClient() *http.Client {
	return netguard.ConfiguredHTTPClient(30 * time.Second)
}
