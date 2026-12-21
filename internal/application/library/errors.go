// Package library 提供本地资源库（图片库与商品模板）的应用用例与消费者定义的端口。
package library

import (
	"errors"
	"strings"
)

// ErrImageNotFound 表示图片不存在或不属于当前用户。
var ErrImageNotFound = errors.New("图片不存在")

// ErrTemplateNotFound 表示商品模板不存在或不属于当前用户。
var ErrTemplateNotFound = errors.New("商品模板不存在")

// ErrCloneSourceNotFound 表示源商品不存在或不属于当前用户，不透露其他用户的商品身份。
var ErrCloneSourceNotFound = errors.New("源商品不存在或无权访问")

// CloneSourceReadError 标识平台读取阶段失败，与本地仓储故障区分；Error 不暴露平台正文或地址。
type CloneSourceReadError struct {
	// Cause 仅供错误分类和取消传播，不直接进入 HTTP 响应。
	Cause error
}

// Error 返回平台读取失败的固定文案，不包含 Cause 的不可信内容。
func (*CloneSourceReadError) Error() string { return "源商品平台读取失败" }

// Unwrap 保留取消、风控与会话错误分类，不改变其重试语义。
func (failure *CloneSourceReadError) Unwrap() error { return failure.Cause }

// ValidationError 表示可直接展示给用户的输入校验失败，不含任何敏感信息。
type ValidationError struct {
	// Message 是面向用户的失败原因。
	Message string
}

// Error 返回校验失败原因。
func (e *ValidationError) Error() string { return e.Message }

// invalid 构造一个输入校验错误。
func invalid(message string) error { return &ValidationError{Message: message} }

// ImageInUseError 表示图片仍被商品模板、回复、卡密或发货模板引用，不能删除。
type ImageInUseError struct {
	// Templates 是引用该图片的位置说明（例如“商品模板「春季」”“关键词「你好」”）。
	Templates []string
}

// Error 返回包含引用模板名称的说明。
func (e *ImageInUseError) Error() string {
	return "图片仍被以下位置引用: " + strings.Join(e.Templates, "、")
}
