package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"xianyu-go/internal/logging"
	"xianyu-go/internal/logsafe"
)

// statusClientClosedRequest 表示客户端在响应前主动断开（沿用 nginx 的 499 约定）。此时已无人接收响应，该值只用于日志归类。
const statusClientClosedRequest = 499

// failureStatus 返回本次失败应使用的状态码：客户端已断开且失败原因正是该取消时返回 499，否则原样返回 status。
// 两个条件缺一不可：断开期间发生的数据库等真实故障，以及请求未断开时的内部取消，都必须保留原状态码。
func failureStatus(r *http.Request, status int, err error) int {
	if errors.Is(r.Context().Err(), context.Canceled) && errors.Is(err, context.Canceled) {
		return statusClientClosedRequest
	}
	return status
}

// clientClosedLevel 返回客户端断开时的日志等级：读请求没有副作用记 Debug；写请求可能只完成一部分，记 Warn 以便核对。
func clientClosedLevel(method string) slog.Level {
	if method == http.MethodGet || method == http.MethodHead {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}

// logRequestFailure 记录 writeInternalErr* 的失败原因；status 是 failureStatus 的结果，499 按 clientClosedLevel 降级。
// 只能由 writeInternalErr* 直接调用，以保证 caller 指向业务位置。
func logRequestFailure(r *http.Request, status int, err error) {
	if status == statusClientClosedRequest {
		logging.LogAt(r.Context(), nil, 2, clientClosedLevel(r.Method), "客户端已断开，接口处理中止", "status", status, "err", logsafe.Error(err))
		return
	}
	logInternalFailureAt(r.Context(), 3, status, err)
}

// logInternalFailure 在 HTTP 边界记录一次接口失败的底层原因。
//
// 接口响应只携带稳定的固定文案，数据库、应用服务或上游返回的真实错误如果不在这里记录就会彻底丢失。
// ctx 是请求上下文（自动带上 request_id、user_id）；status 是即将返回的 HTTP 状态码，用于决定日志等级：
// 500/502/504 记 Error，503（服务未启用等可恢复状态）与其余状态记 Warn；err 是底层错误，写入前经 logsafe 去除 URL 查询与凭证键值，不含请求正文。
// caller 经 logging.LogAt 指向调用 writeInternalErr 的业务位置，而不是本函数。
func logInternalFailure(ctx context.Context, status int, err error) {
	logInternalFailureAt(ctx, 2, status, err)
}

// logInternalFailureAt 是 logInternalFailure 的实现；skip 是 logging.LogAt 需要跳过的调用栈层数，
// 直接调用 logInternalFailure 时为 2（跳过本函数与 logInternalFailure），经 writeInternalErr* 与 logRequestFailure 调用时为 3。
func logInternalFailureAt(ctx context.Context, skip int, status int, err error) {
	if err == nil {
		return
	}
	// level 是本次失败的日志等级，服务端故障按 Error，客户端可纠正的失败按 Warn。
	level := slog.LevelWarn
	if status >= http.StatusInternalServerError && status != http.StatusServiceUnavailable {
		level = slog.LevelError
	}
	logging.LogAt(ctx, nil, skip, level, "接口处理失败", "status", status, "err", logsafe.Error(err))
}

// writeInternalErr 记录底层错误后写统一错误响应；响应内容与 writeErr 完全一致，不暴露 err。
// 客户端已断开导致的取消改记 499，不作为服务端错误。
// r 提供请求上下文，status 与 msg 是返回给前端的状态码和固定文案，err 是仅写入日志的底层错误。
func writeInternalErr(w http.ResponseWriter, r *http.Request, status int, msg string, err error) {
	status = failureStatus(r, status, err)
	logRequestFailure(r, status, err)
	if writePlatformBlock(w, status, "", err) {
		return
	}
	writeErr(w, status, msg)
}

// writeInternalErrRequest 记录底层错误后写带请求追踪标识的统一错误响应；响应内容与 writeErrRequest 完全一致。
// 参数含义同 writeInternalErr。
func writeInternalErrRequest(w http.ResponseWriter, r *http.Request, status int, msg string, err error) {
	status = failureStatus(r, status, err)
	logRequestFailure(r, status, err)
	if writePlatformBlock(w, status, middleware.GetReqID(r.Context()), err) {
		return
	}
	writeErrRequest(w, r, status, msg)
}
