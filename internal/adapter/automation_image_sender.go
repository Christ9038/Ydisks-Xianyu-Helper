package adapter

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	accountmanager "xianyu-go/internal/account"
	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/netguard"
	"xianyu-go/internal/xianyu/mtop"
)

// automationImageMaxBytes 限制一次自动发货从远程 URL 读取的图片体积，避免无状态容器被单个卡密占满内存。
const automationImageMaxBytes = 10 << 20

// automationImageDownloader 只在一次自动发货内下载图片内容；返回值不会写入本地文件或数据库。
type automationImageDownloader func(ctx context.Context, rawURL string) (data []byte, contentType string, filename string, err error)

// automationImageUploader 定义自动化图片上传所需的最小平台能力，凭证始终封装在 adapter 内部。
type automationImageUploader interface {
	// UploadChatImage 将内存中的图片上传为当前账号可发送的闲鱼图片地址。
	UploadChatImage(ctx context.Context, accountID, filename, contentType string, data []byte) (chatapp.ImageUpload, error)
}

// automationImageSenderProvider 将在线账号发送器包装为图片卡密的下载、上传、发送流水线。
type automationImageSenderProvider struct {
	// manager 按账号标识返回当前在线的 WebSocket 发送器。
	manager *accountmanager.Manager
	// uploader 负责以实际发货账号上传图片，并在需要时同步刷新后的凭证。
	uploader automationImageUploader
	// downloader 在每次发送前临时读取卡密 URL 指向的图片字节。
	downloader automationImageDownloader
	// libraryImages 按发送账号的所有者读取图片库图片；为空时图片库图片按确定未发送处理。
	libraryImages automationLibraryImageReader
}

// automationLibraryImageReader 定义自动化发货按账号所有者读取图片库图片的能力，返回值与 automationImageDownloader 同形。
type automationLibraryImageReader func(ctx context.Context, accountID string, imageID int64) (data []byte, contentType string, filename string, err error)

// automationImageSender 把单个账号的原始发送器与图片下载、上传能力绑定，避免自动化领域接触协议或凭证。
type automationImageSender struct {
	// accountID 是本次自动化发货实际使用的平台账号标识。
	accountID string
	// sender 是账号运行时提供的最终 WebSocket 发送器。
	sender automation.MessageSender
	// uploader 将下载结果转换为闲鱼图片地址。
	uploader automationImageUploader
	// downloader 只在发送图片时执行远程读取。
	downloader automationImageDownloader
	// libraryImages 只在发送图片库图片时读取本地图片库。
	libraryImages automationLibraryImageReader
}

// NewAutomationImageSenderProvider 创建自动化中心使用的图片发送器来源。
// 图片 URL 不持久化为本地文件，下载和上传都限定在单次自动化动作的上下文内。
func NewAutomationImageSenderProvider(store *db.Store, manager *accountmanager.Manager, clientProvider func() mtop.Client) automation.SenderProvider {
	// uploader 复用聊天图片上传适配器，确保凭证刷新写回和在线运行时同步保持一致。
	uploader := NewChatImageUploader(store, clientProvider, manager)
	// provider 保存图片发送来源；图片库读取来源构造失败（上传根目录为空）时保持为空，图片库图片按确定未发送处理。
	provider := automationImageSenderProvider{
		manager: manager, uploader: uploader, downloader: downloadAutomationImage,
	}
	// libraryErr 保存构造图片库读取来源的失败原因，失败时保持未装配；libraryImages 是图片库读取来源，供发送图片库图片时取字节。
	if libraryImages, libraryErr := NewLibraryImageSource(store); libraryErr == nil {
		provider.libraryImages = libraryImages.ReadLibraryImage
	}
	return provider
}

// Sender 返回指定在线账号的发送包装器；账号离线或初始化不完整时维持既有不可发送语义。
func (p automationImageSenderProvider) Sender(accountID string) (automation.MessageSender, bool) {
	if p.manager == nil || p.uploader == nil || p.downloader == nil {
		return nil, false
	}
	// sender、ok 分别表示账号运行时的原始发送器和其在线可用状态。
	sender, ok := p.manager.GetInstance(accountID)
	if !ok || sender == nil {
		return nil, false
	}
	return automationImageSender{
		accountID: accountID, sender: sender, uploader: p.uploader, downloader: p.downloader, libraryImages: p.libraryImages,
	}, true
}

// SendText 发送自动化文本，并要求账号运行时等待自身 WebSocket 回显后再报告成功。
func (s automationImageSender) SendText(ctx context.Context, chatID, toUserID, text string) error {
	if s.sender == nil {
		return fmt.Errorf("%w: 账号发送器未初始化", automation.ErrMessageNotSent)
	}
	return s.sender.SendText(engine.WithOutgoingEchoConfirmation(ctx), chatID, toUserID, text)
}

// AutomationReady 透传账号运行时的 WebSocket 就绪状态，使自动化能在请求 API 卡密前阻止尚未完成注册的账号。
func (s automationImageSender) AutomationReady() bool {
	if s.sender == nil {
		return false
	}
	// readySender 是实现连接就绪报告能力的账号运行时发送器。
	readySender, ok := s.sender.(interface{ AutomationReady() bool })
	if !ok {
		return true
	}
	return readySender.AutomationReady()
}

// SendImage 将图片卡密 URL 在内存中下载、上传到闲鱼图片服务后，再交给账号运行时发送。
// 下载或上传失败发生在 WebSocket 写入之前，必须标记为确定未发送以允许自动化安全重试。
func (s automationImageSender) SendImage(ctx context.Context, chatID, toUserID, imageURL string, cardID int64, _, _ int) error {
	if s.sender == nil || s.uploader == nil || s.downloader == nil {
		return fmt.Errorf("%w: 图片发送器未初始化", automation.ErrMessageNotSent)
	}
	// data、contentType、filename 和 err 分别保存远程图片的瞬时字节、媒体类型、上传名称和下载错误。
	data, contentType, filename, err := s.downloader(ctx, imageURL)
	if err != nil {
		return fmt.Errorf("%w: 下载图片卡密失败: %v", automation.ErrMessageNotSent, err)
	}
	return s.uploadAndSend(ctx, chatID, toUserID, cardID, data, contentType, filename)
}

// SendLibraryImage 读取发送账号所有者图片库中的图片，并复用与 URL 图片相同的上传、真实宽高和回显确认发送。
// 读取失败发生在 WebSocket 写入之前，必须标记为确定未发送以允许自动化安全重试。
func (s automationImageSender) SendLibraryImage(ctx context.Context, chatID, toUserID string, imageID, cardID int64) error {
	if s.sender == nil || s.uploader == nil || s.libraryImages == nil {
		return fmt.Errorf("%w: 图片库发送器未初始化", automation.ErrMessageNotSent)
	}
	// data、contentType、filename 和 err 分别保存图片库图片的瞬时字节、媒体类型、上传名称和读取错误。
	data, contentType, filename, err := s.libraryImages(ctx, s.accountID, imageID)
	if err != nil {
		return fmt.Errorf("%w: 读取图片库图片失败: %v", automation.ErrMessageNotSent, err)
	}
	return s.uploadAndSend(ctx, chatID, toUserID, cardID, data, contentType, filename)
}

// uploadAndSend 将内存中的图片上传到闲鱼图片服务，并用真实宽高通过账号运行时发送；URL 图片与图片库图片共用这一条发送链路。
// 上传失败发生在 WebSocket 写入之前，必须标记为确定未发送。
func (s automationImageSender) uploadAndSend(ctx context.Context, chatID, toUserID string, cardID int64, data []byte, contentType, filename string) error {
	// uploaded、err 保存闲鱼图片服务返回的发送地址和上传阶段错误。
	uploaded, err := s.uploader.UploadChatImage(ctx, s.accountID, filename, contentType, data)
	if err != nil {
		return fmt.Errorf("%w: 上传图片卡密失败: %v", automation.ErrMessageNotSent, err)
	}
	if strings.TrimSpace(uploaded.URL) == "" {
		return fmt.Errorf("%w: 上传图片卡密未返回地址", automation.ErrMessageNotSent)
	}
	return s.sender.SendImage(engine.WithOutgoingEchoConfirmation(ctx), chatID, toUserID, uploaded.URL, cardID, uploaded.Width, uploaded.Height)
}

// UpdateCookie 将账号运行时主动更新的 Cookie 透传给原始发送器，不改变既有凭证协调责任。
func (s automationImageSender) UpdateCookie(cookieStr string) {
	if s.sender != nil {
		s.sender.UpdateCookie(cookieStr)
	}
}

// downloadAutomationImage 提供聊天应用和自动化发货共用的公网图片下载规则。
func downloadAutomationImage(ctx context.Context, rawURL string) ([]byte, string, string, error) {
	// parsedURL 和 parseErr 保存规范化后的来源地址及其解析错误。
	parsedURL, parseErr := url.Parse(strings.TrimSpace(rawURL))
	if parseErr != nil || parsedURL.Scheme == "" || parsedURL.Hostname() == "" || parsedURL.User != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return nil, "", "", fmt.Errorf("图片 URL 无效")
	}
	// request 和 requestErr 保存绑定调用方取消边界的图片下载请求及构造错误。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if requestErr != nil {
		return nil, "", "", fmt.Errorf("创建图片下载请求失败")
	}
	// client 只允许访问公网地址，并在重定向时重新校验目标地址，避免 URL 触发 SSRF。
	client := netguard.ConfiguredHTTPClient(30 * time.Second)
	// response 和 responseErr 保存远程响应及网络访问错误。
	response, responseErr := client.Do(request)
	if responseErr != nil {
		return nil, "", "", fmt.Errorf("下载图片失败")
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, "", "", fmt.Errorf("下载图片返回 HTTP %d", response.StatusCode)
	}
	// data 和 readErr 保存受大小限制的图片字节及读取错误。
	data, readErr := io.ReadAll(io.LimitReader(response.Body, automationImageMaxBytes+1))
	if readErr != nil {
		return nil, "", "", fmt.Errorf("读取图片失败")
	}
	if len(data) == 0 || len(data) > automationImageMaxBytes {
		return nil, "", "", fmt.Errorf("图片大小必须在 1 B 到 10 MiB 之间")
	}
	// contentType 保存响应媒体类型；缺失或通用类型时使用实际图片字节识别。
	contentType := strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0])
	if !strings.HasPrefix(strings.ToLower(contentType), "image/") {
		// 对象存储常返回 binary/octet-stream 等通用类型，是否为图片以实际字节为准。
		contentType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(strings.ToLower(contentType), "image/") {
		return nil, "", "", fmt.Errorf("远程内容不是图片")
	}
	// filename 保存来源路径中的上传名称，无法提取时使用稳定默认名称。
	filename := filepath.Base(parsedURL.Path)
	if filename == "." || filename == "/" || filename == "" {
		filename = "image"
	}
	return data, contentType, filename, nil
}

// 编译期确认自动化图片包装器保持自动化中心依赖的最小发送契约。
var _ automation.MessageSender = automationImageSender{}
